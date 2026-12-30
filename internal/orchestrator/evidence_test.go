package orchestrator

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func observation(outcome, result string) *Observation {
	return &Observation{Command: "go test ./fixture -run TestContract", Outcome: outcome, Result: result}
}
func evidencePlan(kind string) Report {
	return Report{Status: "ready", Summary: "Plan", Steps: []string{"Verify contract"}, Checks: []string{"Run regression check"}, Paths: []string{"fixture/"}, Evidence: &Evidence{Kind: kind, Contract: "Expected fixture response is retained", Before: observation("fail", "Fixture regression failed: expected original response")}}
}
func evidenceCandidate(kind string) Report {
	return Report{Status: "candidate", Summary: "Candidate", Checks: []string{"Local regression passed"}, Evidence: &Evidence{Kind: kind, Contract: "Expected fixture response is retained", Before: observation("fail", "Fixture regression failed before the edit"), After: observation("pass", "Fixture regression passed after the edit")}}
}
func evidenceReview(kind string) Report {
	return Report{Status: "approved", Summary: "Local review", Evidence: &Evidence{Kind: kind, Contract: "Expected fixture response is retained", After: observation("pass", "Independent fixture check passed"), Review: "Reviewed exact diff and compared actual red/green evidence with expected contract"}}
}
func TestEvidenceBugfixRequiresRedGreenOrExplicitGate(t *testing.T) {
	task := Task{EvidencePolicy: evidencePolicyVersion}
	plan := evidencePlan("bugfix")
	prior := []Entry{{"plan", 0, plan}}
	candidate := evidenceCandidate("bugfix")
	if e := evidenceContext(task, "execute", candidate, prior, []string{"fixture/service.go", "fixture/service_test.go"}, true); e != nil {
		t.Fatal(e)
	}
	candidate.Evidence.Before = observation("pass", "Baseline unexpectedly green")
	if e := evidenceContext(task, "execute", candidate, prior, nil, false); e == nil {
		t.Fatal("green-only bugfix approved")
	}
	candidate.Evidence.Before = &Observation{Outcome: "unavailable", Result: "External failing reproduction unavailable locally"}
	if e := evidenceContext(task, "execute", candidate, prior, nil, false); e == nil {
		t.Fatal("unavailable red accepted without gate")
	}
	candidate.ReleaseGates = []string{"Unverified external failing reproduction"}
	if e := evidenceContext(task, "execute", candidate, prior, nil, false); e != nil {
		t.Fatal("verified local candidate plus gate rejected", e)
	}
	candidate.Evidence.After = &Observation{Outcome: "unavailable", Result: "Cannot verify essential local contract"}
	if e := evidenceContext(task, "execute", candidate, prior, nil, false); e == nil {
		t.Fatal("essential local verification unavailable yet candidate accepted")
	}
	candidate.Status = "blocked"
	if e := evidenceContext(task, "execute", candidate, prior, nil, false); e != nil {
		t.Fatal("honest blocked report refused", e)
	}
}
func TestTestOnlyApprovalRequiresIndependentContractEvidence(t *testing.T) {
	task := Task{EvidencePolicy: evidencePolicyVersion}
	plan := evidencePlan("bugfix")
	prior := []Entry{{"plan", 0, plan}}
	candidate := evidenceCandidate("other")
	if e := evidenceContext(task, "execute", candidate, prior, []string{"src/test/java/ContractTest.java"}, true); e == nil {
		t.Fatal("test-only mislabeled as other")
	}
	candidate = evidenceCandidate("test-only")
	if e := evidenceContext(task, "execute", candidate, prior, []string{"src/test/java/ContractTest.java"}, true); e == nil {
		t.Fatal("unjustified test-only candidate")
	}
	candidate.Evidence.AssertionReason = "Old test expected the deprecated fixture error, but the existing documented contract returns the original response; correction preserves behavior and does not skip assertions."
	if e := evidenceContext(task, "execute", candidate, prior, []string{"src/test/java/ContractTest.java"}, true); e != nil {
		t.Fatal(e)
	}
	if e := evidenceContext(task, "execute", candidate, prior, []string{"src/main/java/Contract.java"}, true); e == nil {
		t.Fatal("production relabeled as test-only")
	}
	prior = append(prior, Entry{"execute", 0, candidate})
	review := evidenceReview("test-only")
	if e := evidenceContext(task, "review", review, prior, []string{"src/test/java/ContractTest.java"}, true); e == nil {
		t.Fatal("unjustified test-only approval")
	}
	review.Evidence.AssertionReason = "Independently inspected base contract and exact assertion; old expected value contradicts documented response. New assertion retains contract and detects regression."
	if e := evidenceContext(task, "review", review, prior, []string{"src/test/java/ContractTest.java"}, true); e != nil {
		t.Fatal("genuine evidence rejected", e)
	}
	review.Evidence.Kind = "other"
	if e := evidenceContext(task, "review", review, prior, nil, false); e == nil {
		t.Fatal("review changed actual executor kind")
	}
}
func TestCIPolicyRequiresNegativeAndRecoveryEvidence(t *testing.T) {
	task := Task{EvidencePolicy: evidencePolicyVersion}
	plan := evidencePlan("ci-policy")
	prior := []Entry{{"plan", 0, plan}}
	candidate := evidenceCandidate("ci-policy")
	if e := evidenceContext(task, "execute", candidate, prior, []string{".github/workflows/ci.yml"}, true); e == nil {
		t.Fatal("happy path alone accepted")
	}
	candidate.Evidence.Negative = observation("pass", "Simulated failing check correctly stopped workflow")
	if e := evidenceContext(task, "execute", candidate, prior, nil, false); e == nil {
		t.Fatal("recovery check absent")
	}
	mislabeled := evidenceCandidate("other")
	if e := evidenceContext(task, "execute", mislabeled, []Entry{{"plan", 0, evidencePlan("other")}}, []string{".gitlab-ci.yml"}, true); e == nil {
		t.Fatal("actual CI configuration slipped past recovery verification")
	}
	candidate.Evidence.Recovery = observation("pass", "Simulated recovery correctly resumed valid workflow")
	if e := evidenceContext(task, "execute", candidate, prior, nil, false); e != nil {
		t.Fatal(e)
	}
}
func TestEvidenceVersionAndCachedReport(t *testing.T) {
	legacy := Task{}
	current := Task{EvidencePolicy: evidencePolicyVersion}
	old := Report{Status: "ready", Summary: "Legacy plan", Steps: []string{"edit"}, Checks: []string{"verify"}, Paths: []string{"fixture/"}}
	if e := validateTaskReport(legacy, "plan", old); e != nil {
		t.Fatal("legacy checkpoint rejected", e)
	}
	if e := validateTaskReport(current, "plan", old); e == nil {
		t.Fatal("new task allowed absent structured evidence")
	}
	history := t.TempDir()
	if e := writeJSON(filepath.Join(history, "plan-0.json"), old); e != nil {
		t.Fatal(e)
	}
	calls := 0
	runner := func(string, int, []Entry) (Report, error) { calls++; return Report{}, errors.New("unexpected call") }
	_, e := flowWithPolicy(history, true, runner, func([]string) error { return nil }, func(p string, r Report, prior []Entry) error {
		return evidenceContext(current, p, r, prior, nil, false)
	})
	if e == nil || calls != 0 {
		t.Fatal("new task reused evidence-free cached plan", e, calls)
	}
	r, e := flow(history, true, runner, func([]string) error { return nil })
	if e != nil || r.Status != "planned" || calls != 0 {
		t.Fatal("legacy checkpoint compatibility broken", r, e, calls)
	}
}
func TestEvidenceRolePromptsApplyToQuick(t *testing.T) {
	k := Kit{Data: t.TempDir()}
	p, e := k.workflow("/tmp/fixture", "plan")
	if e != nil {
		t.Fatal(e)
	}
	x, e := k.workflow("/tmp/fixture", "execute")
	if e != nil {
		t.Fatal(e)
	}
	r, e := k.workflow("/tmp/fixture", "review")
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"actual behavior/contract", "including quick"} {
		if !strings.Contains(p, s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"BEFORE editing", "including quick", "assertion_reason", "negative and recovery"} {
		if !strings.Contains(x, s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"test weakening", "actual tracked", "even to quick"} {
		if !strings.Contains(r, s) {
			t.Fatal(s)
		}
	}
}
