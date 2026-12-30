package orchestrator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func reviewFixture(t *testing.T) (Kit, string) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	repo := filepath.Join(root, "repo")
	if e = os.Mkdir(repo, 0700); e != nil {
		t.Fatal(e)
	}
	cmd := func(args ...string) {
		t.Helper()
		if _, e := git(repo, args...); e != nil {
			t.Fatal(e)
		}
	}
	cmd("init", "-b", "main")
	if e = os.WriteFile(filepath.Join(repo, "a.txt"), []byte("base"), 0600); e != nil {
		t.Fatal(e)
	}
	cmd("add", ".")
	cmd("-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-m", "base")
	models := map[string]Model{}
	for _, p := range phases {
		models[p] = Model{"test", "high"}
	}
	k := Kit{Root: root, Data: filepath.Join(root, "data"), Config: Config{Repositories: map[string]string{"demo": repo}, Models: models}}
	id, e := k.enqueue("demo", "scope fixture", "HEAD", "auto", "auto", "")
	if e != nil {
		t.Fatal(e)
	}
	if e = k.prepare(id); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(k.work(id), "a.txt"), []byte("candidate"), 0600); e != nil {
		t.Fatal(e)
	}
	return k, id
}

func TestBoundedOperatorReworkPreservesCheckpointsAndGates(t *testing.T) {
	k, id := reviewFixture(t)
	history := k.hist(id)
	var calls []string
	runner := func(p string, n int, previous []Entry) (Report, error) {
		calls = append(calls, fmt.Sprintf("%s-%d", p, n))
		switch p {
		case "plan":
			return Report{Status: "ready", Summary: "Plan", Steps: []string{"edit"}, Checks: []string{"test"}, Paths: []string{"a.txt"}}, nil
		case "execute":
			if n == automaticRounds && (len(previous) != 5 || previous[4].Report.Status != "changes_required") {
				t.Fatal("manual executor lacks latest review", previous)
			}
			return Report{Status: "candidate", Summary: "Candidate", Checks: []string{"local test passed"}, ReleaseGates: []string{"Production smoke check (not run)"}}, nil
		case "review":
			if n == automaticRounds {
				return Report{Status: "changes_required", Summary: "Final local defects remain", Findings: []string{"remaining finding"}, ReleaseGates: []string{"Release approval not obtained"}}, nil
			}
			return Report{Status: "changes_required", Summary: "Fix finding", Findings: []string{"specific local defect"}, ReleaseGates: []string{"Production smoke check (not run)", "Release approval not obtained"}}, nil
		}
		return Report{}, errors.New("unexpected role")
	}
	scope := func(paths []string) error {
		a, e := k.changed(id)
		if e != nil {
			return e
		}
		return checkScope(paths, a)
	}
	r, e := flow(history, false, runner, scope)
	if e != nil || r.Status != "changes_required" || len(r.History) != 5 || len(calls) != 5 {
		t.Fatal(r, e, calls)
	}
	want := []string{"Production smoke check (not run)", "Release approval not obtained"}
	if !slices.Equal(r.ReleaseGates, want) {
		t.Fatal(r.ReleaseGates)
	}
	if e = writeJSON(k.path(id, ".review"), r); e != nil {
		t.Fatal(e)
	}
	if k.visibleState(id) != "CHANGES REQUIRED" {
		t.Fatal(k.visibleState(id))
	}
	original, e := os.ReadFile(filepath.Join(history, "plan-0.json"))
	if e != nil {
		t.Fatal(e)
	}
	// A path outside frozen scope must reject the explicit rework request.
	extra := filepath.Join(k.work(id), "extra.txt")
	os.WriteFile(extra, []byte("outside"), 0600)
	if e = k.rework(id); e == nil || k.state(id) != "REVIEW" {
		t.Fatal("out-of-scope approval accepted", e)
	}
	os.Remove(extra)
	if e = k.rework(id); e != nil {
		t.Fatal(e)
	}
	if k.state(id) != "WORKTREE" || k.visibleState(id) == "LOCAL REVIEW" {
		t.Fatal("retry masked", k.visibleState(id))
	}
	if e = k.rework(id); e == nil {
		t.Fatal("duplicate authorization accepted")
	}
	r, e = flow(history, false, runner, scope)
	if e != nil || r.Status != "changes_required" || len(r.History) != 7 || !slices.Equal(r.ReleaseGates, want) {
		t.Fatal(r, e)
	}
	if strings.Join(calls, ",") != "plan-0,execute-0,review-0,execute-1,review-1,execute-2,review-2" {
		t.Fatal("prior phases rerun", calls)
	}
	retained, e := os.ReadFile(filepath.Join(history, "plan-0.json"))
	if e != nil || string(retained) != string(original) {
		t.Fatal("plan changed")
	}
	var permit ReworkApproval
	if readJSON(filepath.Join(history, "rework-approval.json"), &permit) != nil || permit.Previous.Status != "changes_required" || len(permit.Previous.History) != 5 {
		t.Fatal("operator archive lost")
	}
	if e = writeJSON(k.path(id, ".review"), r); e != nil {
		t.Fatal(e)
	}
	if e = k.rework(id); e == nil {
		t.Fatal("fourth round allowed")
	}
	if !slices.Equal(k.outstandingGates(id), want) {
		t.Fatal("gates not visible", k.outstandingGates(id))
	}
	// Missing prior checkpoint fails closed even with operator authorization.
	os.Remove(filepath.Join(history, "plan-0.json"))
	if _, e = flow(history, false, runner, scope); e == nil || len(calls) != 7 {
		t.Fatal("missing checkpoint triggered new plan", e, calls)
	}
}

func TestLocalApprovalAndBlockedCandidate(t *testing.T) {
	k, id := reviewFixture(t)
	history := k.hist(id)
	gates := []string{"Unverified live deployment check"}
	calls := 0
	blocked := true
	runner := func(p string, n int, prior []Entry) (Report, error) {
		calls++
		switch p {
		case "plan":
			return Report{Status: "ready", Summary: "Plan", Steps: []string{"change"}, Checks: []string{"test"}, Paths: []string{"a.txt"}}, nil
		case "execute":
			if blocked {
				return Report{Status: "blocked", Summary: "Cannot verify essential local behavior", ReleaseGates: gates}, nil
			}
			return Report{Status: "candidate", Summary: "Local verification complete", Checks: []string{"local check passed"}}, nil
		case "review":
			return Report{Status: "approved", Summary: "Local evidence sound", ReleaseGates: []string{"External audit outstanding"}}, nil
		}
		return Report{}, errors.New("unexpected")
	}
	scope := func(paths []string) error { return nil }
	r, e := flow(history, false, runner, scope)
	if e != nil || r.Status != "blocked" || calls != 2 {
		t.Fatal(r, e, calls)
	}
	if e = k.pause(id); e != nil {
		t.Fatal(e)
	}
	if e = k.rework(id); e == nil {
		t.Fatal("blocked executor granted manual review")
	}
	if e = k.resume(id); e != nil {
		t.Fatal(e)
	}
	blocked = false
	r, e = flow(history, false, runner, scope)
	if e != nil || r.Status != "approved" || calls != 4 || !slices.Equal(r.ReleaseGates, []string{gates[0], "External audit outstanding"}) {
		t.Fatal(r, e, calls)
	}
	if e = writeJSON(k.path(id, ".review"), r); e != nil {
		t.Fatal(e)
	}
	if k.visibleState(id) != "LOCAL REVIEW" {
		t.Fatal(k.visibleState(id))
	}
	if e = k.rework(id); e == nil {
		t.Fatal("approved candidate rework authorized")
	}
}

func TestInvalidGateAndCorruptCheckpointFailClosed(t *testing.T) {
	for _, r := range []Report{
		{Status: "candidate", Summary: "candidate", Checks: []string{"ok"}, ReleaseGates: []string{" "}},
		{Status: "blocked", Summary: "blocked", ReleaseGates: []string{strings.Repeat("x", 2001)}},
	} {
		if e := validate("execute", r); e == nil {
			t.Fatal("invalid release gate accepted")
		}
	}
	history := t.TempDir()
	os.WriteFile(filepath.Join(history, "plan-0.json"), []byte("{broken"), 0600)
	calls := 0
	_, e := flow(history, false, func(string, int, []Entry) (Report, error) { calls++; return Report{}, nil }, func([]string) error { return nil })
	if e == nil || calls != 0 {
		t.Fatal("corrupt checkpoint rerun", e, calls)
	}
}

func TestRoleInstructionsSeparateReleaseAndLocalEvidence(t *testing.T) {
	k := Kit{Data: t.TempDir()}
	eText, e := k.workflow("/tmp/fixture", "execute")
	if e != nil {
		t.Fatal(e)
	}
	rText, e := k.workflow("/tmp/fixture", "review")
	if e != nil {
		t.Fatal(e)
	}
	for _, phrase := range []string{"latest review findings", "release_gates", "never claim a gate passed"} {
		if !strings.Contains(eText, phrase) {
			t.Fatal(phrase)
		}
	}
	for _, phrase := range []string{"release_gates", "unverified conditions", "HUMAN LOCAL review only"} {
		if !strings.Contains(rText, phrase) {
			t.Fatal(phrase)
		}
	}
}
