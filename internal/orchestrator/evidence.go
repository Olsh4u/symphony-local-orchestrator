package orchestrator

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Observation describes actual reported evidence, or an explicit reason it
// could not be obtained. The coordinator validates structure, not truth.
type Observation struct {
	Command string `json:"command,omitempty"`
	Outcome string `json:"outcome"`
	Result  string `json:"result"`
}
type Evidence struct {
	Kind            string       `json:"kind"`
	Contract        string       `json:"contract"`
	Before          *Observation `json:"before,omitempty"`
	After           *Observation `json:"after,omitempty"`
	AssertionReason string       `json:"assertion_reason,omitempty"`
	Negative        *Observation `json:"negative,omitempty"`
	Recovery        *Observation `json:"recovery,omitempty"`
	Review          string       `json:"review,omitempty"`
}

const evidencePolicyVersion = 1

func boundedText(s string) bool { return strings.TrimSpace(s) != "" && len(s) <= 4000 }
func checkObservation(o *Observation) error {
	if o == nil {
		return nil
	}
	if !boundedText(o.Result) || len(o.Command) > 4000 {
		return errors.New("observation requires bounded actual result or unavailable reason")
	}
	switch o.Outcome {
	case "pass", "fail":
		if !boundedText(o.Command) {
			return errors.New("observed check requires the actual command")
		}
	case "unavailable":
	default:
		return errors.New("observation outcome must be pass, fail, or unavailable")
	}
	return nil
}
func passed(o *Observation) bool { return o != nil && o.Outcome == "pass" }
func redOrUnavailable(o *Observation) bool {
	return o != nil && (o.Outcome == "fail" || o.Outcome == "unavailable")
}
func validEvidence(phase string, r Report, required bool) error {
	evidence := r.Evidence
	if evidence == nil {
		if required && (r.Status == "ready" || r.Status == "candidate" || r.Status == "approved") {
			return errors.New("evidence-first policy requires a structured evidence report")
		}
		return nil
	}
	for _, o := range []*Observation{evidence.Before, evidence.After, evidence.Negative, evidence.Recovery} {
		if e := checkObservation(o); e != nil {
			return e
		}
	}
	if len(evidence.AssertionReason) > 4000 || len(evidence.Review) > 4000 || len(evidence.Contract) > 4000 {
		return errors.New("oversized evidence detail")
	}
	if r.Status == "blocked" || r.Status == "changes_required" {
		return nil
	}
	switch evidence.Kind {
	case "bugfix", "test-only", "other", "ci-policy":
	default:
		return errors.New("evidence requires change kind: bugfix, test-only, other, or ci-policy")
	}
	if !boundedText(evidence.Contract) {
		return errors.New("evidence requires actual behavior/contract")
	}
	if phase == "plan" {
		if evidence.Before == nil {
			return errors.New("plan requires actual baseline/failure evidence or explicit unavailable reason")
		}
		return nil // expected verification already required in plan checks
	}
	if !passed(evidence.After) {
		return errors.New("candidate/approval requires a passing observed local check; block if essential local verification is unavailable")
	}
	if evidence.Kind == "test-only" && !boundedText(evidence.AssertionReason) {
		return errors.New("test-only change requires evidence of the incorrect assertion and why the contract remains preserved")
	}
	if phase == "execute" {
		if evidence.Kind == "bugfix" || evidence.Kind == "test-only" {
			if !redOrUnavailable(evidence.Before) {
				return errors.New("bugfix/test-only candidate requires failing reproduction before green result, or explicit unavailable reason")
			}
			if evidence.Before.Outcome == "unavailable" && len(r.ReleaseGates) == 0 {
				return errors.New("unavailable failing reproduction requires unverified release gate")
			}
		}
		if evidence.Kind == "ci-policy" && (!passed(evidence.Negative) || !passed(evidence.Recovery)) {
			return errors.New("CI policy candidate requires observed negative and recovery checks")
		}
	}
	if phase == "review" && !boundedText(evidence.Review) {
		return errors.New("independent approval requires concrete diff and evidence review")
	}
	return nil
}

// Only obvious test-only diffs are classified mechanically. Everything else
// still requires the independent reviewer to inspect actual tracked/untracked
// changes; path names alone cannot establish a behavioral contract.
func testOnlyPaths(paths []string) bool {
	if len(paths) == 0 {
		return false
	}
	for _, p := range paths {
		original := filepath.Base(p)
		p = strings.ToLower(filepath.ToSlash(p))
		name := filepath.Base(p)
		isTest := false
		for _, part := range strings.Split(p, "/") {
			if part == "test" || part == "tests" || part == "__tests__" || part == "spec" {
				isTest = true
				break
			}
		}
		if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "test_") && strings.HasSuffix(name, ".py") ||
			strings.HasSuffix(original, "Test.java") || strings.HasSuffix(original, "Tests.java") || strings.Contains(name, ".test.") || strings.Contains(name, ".spec.") {
			isTest = true
		}
		if !isTest {
			return false
		}
	}
	return true
}

func ciConfigPaths(paths []string) bool {
	for _, p := range paths {
		p = strings.ToLower(filepath.ToSlash(p))
		switch p {
		case ".gitlab-ci.yml", ".gitlab-ci.yaml", ".circleci/config.yml", ".circleci/config.yaml", "jenkinsfile", "azure-pipelines.yml", "azure-pipelines.yaml":
			return true
		}
		if strings.HasPrefix(p, ".github/workflows/") || strings.HasPrefix(p, ".gitlab/ci/") {
			return true
		}
	}
	return false
}

func evidenceContext(t Task, phase string, r Report, prior []Entry, actual []string, inspectPaths bool) error {
	if t.EvidencePolicy == 0 {
		return nil
	} // existing tasks/checkpoints remain compatible
	if t.EvidencePolicy != evidencePolicyVersion {
		return errors.New("unknown evidence policy")
	}
	if e := validEvidence(phase, r, true); e != nil {
		return e
	}
	if r.Status == "blocked" || r.Status == "changes_required" || phase == "plan" {
		return nil
	}
	if inspectPaths && testOnlyPaths(actual) && r.Evidence.Kind != "test-only" {
		return errors.New("actual diff is test-only: evidence must justify the changed assertion and preserved contract")
	}
	var plan, execution *Evidence
	for _, entry := range prior {
		if entry.Phase == "plan" {
			plan = entry.Report.Evidence
		}
		if entry.Phase == "execute" {
			execution = entry.Report.Evidence
		}
	}
	if plan == nil {
		return errors.New("evidence-first candidate/approval requires frozen plan evidence")
	}
	if phase == "execute" {
		// A proven test-only correction can replace the initial bug hypothesis;
		// do not evade bugfix/CI verification by relabeling other changes.
		if r.Evidence.Kind != plan.Kind && (r.Evidence.Kind != "test-only" || (inspectPaths && !testOnlyPaths(actual))) {
			return fmt.Errorf("change kind differs from frozen plan without actual test-only correction: %s vs %s", r.Evidence.Kind, plan.Kind)
		}
		if (plan.Kind == "ci-policy" || (inspectPaths && ciConfigPaths(actual))) && (!passed(r.Evidence.Negative) || !passed(r.Evidence.Recovery)) {
			return errors.New("CI-policy plan or actual CI configuration diff requires negative and recovery evidence")
		}
	}
	if phase == "review" {
		if execution == nil || execution.Kind != r.Evidence.Kind {
			return errors.New("independent review must verify the executor's actual change kind")
		}
		if (plan.Kind == "ci-policy" || (inspectPaths && ciConfigPaths(actual))) && (!passed(execution.Negative) || !passed(execution.Recovery)) {
			return errors.New("CI review requires executor negative and recovery evidence")
		}
	}
	return nil
}
