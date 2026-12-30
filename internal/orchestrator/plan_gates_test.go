package orchestrator

import (
	"slices"
	"testing"
)

func TestPlanReleaseGatesAdvanceAndRemainUnverified(t *testing.T) {
	k, id := reviewFixture(t)
	gate := "External release smoke check not run"
	calls := []string{}
	runner := func(phase string, n int, prior []Entry) (Report, error) {
		calls = append(calls, phase)
		switch phase {
		case "plan":
			return Report{Status: "ready", Summary: "Feasible local plan", Steps: []string{"small edit"}, Checks: []string{"local verification"}, Paths: []string{"a.txt"}, ReleaseGates: []string{gate}}, nil
		case "execute":
			if len(prior) != 1 || !slices.Equal(prior[0].Report.ReleaseGates, []string{gate}) {
				t.Fatal("plan gate not carried", prior)
			}
			return Report{Status: "candidate", Summary: "Local check passed", Checks: []string{"verified local evidence"}}, nil
		case "review":
			if len(prior) != 2 || !slices.Equal(prior[0].Report.ReleaseGates, []string{gate}) {
				t.Fatal("review lacks plan gate")
			}
			return Report{Status: "approved", Summary: "Approved only for human local review"}, nil
		}
		t.Fatal("unexpected phase", phase)
		return Report{}, nil
	}
	r, e := flow(k.hist(id), false, runner, func([]string) error { return nil })
	if e != nil || r.Status != "approved" || !slices.Equal(calls, []string{"plan", "execute", "review"}) || !slices.Equal(r.ReleaseGates, []string{gate}) {
		t.Fatal(r, e, calls)
	}
	if !slices.Equal(k.outstandingGates(id), []string{gate}) {
		t.Fatal("gate hidden before terminal marker")
	}
	if e = writeJSON(k.path(id, ".review"), r); e != nil {
		t.Fatal(e)
	}
	if k.visibleState(id) != "LOCAL REVIEW" {
		t.Fatal("release approval wrongly implied")
	}
}
