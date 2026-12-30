package orchestrator

import (
	"path/filepath"
	"testing"
)

func TestProfilePresetsAndLegacyCeilings(t *testing.T) {
	models := map[string]Model{"plan": {"model", "xhigh"}, "execute": {"model", "xhigh"}, "review": {"model", "medium"}}
	for _, tc := range []struct {
		profile, phase, effort string
		timeout                int
	}{
		{"quick", "plan", "low", 180}, {"standard", "execute", "high", 600}, {"standard", "review", "medium", 600}, {"deep", "execute", "xhigh", 1200}, {"", "execute", "xhigh", 1200}, {"auto", "plan", "low", 180},
	} {
		task := Task{Models: models, Timeout: 1200, Profile: tc.profile}
		m, timeout, _, e := phasePreset(task, tc.phase, Report{}, 60)
		if e != nil || m.Effort != tc.effort || timeout != tc.timeout {
			t.Fatal(tc, m, timeout, e)
		}
	}
	m, timeout, _, e := phasePreset(Task{Models: models, Timeout: 60, Profile: "deep"}, "review", Report{}, 1200)
	if e != nil || m.Effort != "medium" || timeout != 60 {
		t.Fatal(m, timeout, e)
	}
}
func TestAutoSelectionFrozenByPlanEvidence(t *testing.T) {
	k, id := reviewFixture(t)
	task, e := k.task(id)
	if e != nil || task.Profile != "auto" || task.Timeout != 1200 {
		t.Fatal(task, e)
	}
	// Later config edits cannot change this task's ceilings.
	k.Config.Timeout = 60
	k.Config.Models["execute"] = Model{"other-model", "low"}
	plan := Report{Status: "ready", Summary: "Plan", Steps: []string{"local edit"}, Checks: []string{"test"}, Paths: []string{"a.txt"}, Complexity: "deep", ComplexityReason: "Changing cross-cutting security rules requires careful isolation checks."}
	if e = writeJSON(filepath.Join(k.hist(id), "plan-0.json"), plan); e != nil {
		t.Fatal(e)
	}
	m, timeout, mode, e := k.phasePreset(task, id, "execute")
	if e != nil || m.Model != "test" || m.Effort != "high" || timeout != 1200 || mode != "deep" {
		t.Fatal(m, timeout, mode, e)
	}
	_, timeout, mode, e = k.phasePreset(task, id, "review")
	if e != nil || timeout != 1200 || mode != "deep" {
		t.Fatal(timeout, mode, e)
	}
	if k.profileLabel(id, task) != "auto/deep" {
		t.Fatal(k.profileLabel(id, task))
	}
	plan.ComplexityReason = ""
	if validate("plan", plan) == nil {
		t.Fatal("deep without concrete reason accepted")
	}
	plan.Complexity = "auto"
	plan.ComplexityReason = "reason"
	if validate("plan", plan) == nil {
		t.Fatal("recursive escalation accepted")
	}
	if validate("execute", Report{Status: "candidate", Summary: "done", Checks: []string{"local test passed"}, Complexity: "deep", ComplexityReason: "want more"}) == nil {
		t.Fatal("executor changed frozen profile")
	}
	task.Profile = "auto"
	if _, _, _, e = phasePreset(task, "execute", Report{}, 1200); e == nil {
		t.Fatal("unclassified auto task escalated without evidence")
	}
	if e = validateTaskReport(task, "plan", Report{Status: "ready", Summary: "No evidence", Steps: []string{"edit"}, Checks: []string{"test"}, Paths: []string{"a.txt"}}); e == nil {
		t.Fatal("auto ready report lacked evidence")
	}
	task.Profile = "quick"
	_, timeout, mode, e = phasePreset(task, "execute", Report{Complexity: "deep", ComplexityReason: "risk"}, 1200)
	if e != nil || mode != "quick" || timeout != 180 {
		t.Fatal("explicit profile overruled")
	}
}
func TestProfileSubmission(t *testing.T) {
	for _, tc := range []struct {
		args          []string
		base, profile string
	}{
		{nil, "HEAD", "auto"}, {[]string{"develop"}, "develop", "auto"}, {[]string{"develop", "--profile", "quick"}, "develop", "quick"}, {[]string{"--profile=deep", "main"}, "main", "deep"},
	} {
		b, p, _, e := parseSubmission(tc.args)
		if e != nil || b != tc.base || p != tc.profile {
			t.Fatal(tc, b, p, e)
		}
	}
	for _, args := range [][]string{{"--profile"}, {"--profile", "unknown"}, {"--profile=quick", "--profile=deep"}, {"main", "other"}} {
		if _, _, _, e := parseSubmission(args); e == nil {
			t.Fatal("invalid arguments accepted", args)
		}
	}
}
