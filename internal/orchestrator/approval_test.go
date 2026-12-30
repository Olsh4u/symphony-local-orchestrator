package orchestrator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApprovalRequiredMatchesOwnedTaskAndSpecificLog(t *testing.T) {
	id := "LAB-000000000001"
	for _, line := range []string{
		"error: Agent run failed for issue_id=" + id + " issue_identifier=" + id + ": {:approval_required, %{}}",
		"warning: Agent task blocked for issue_id=" + id + " issue_identifier=" + id + " session_id=abc: codex turn requires approval",
		"warning: Agent task exited for issue_id=" + id + " session_id=abc reason={:approval_required, %{}}; scheduling retry",
	} {
		if !approvalRequired([]byte(line), id) {
			t.Fatal(line)
		}
	}
	for _, line := range []string{"Task description mentions approval_required", "error: Agent run failed for issue_id=LAB-000000000002 issue_identifier=LAB-000000000002: {:approval_required, %{}}", "warning: Agent task blocked for issue_id=" + id + " issue_identifier=" + id + " session_id=abc: codex turn requires operator input"} {
		if approvalRequired([]byte(line), id) {
			t.Fatal("unexpected block", line)
		}
	}
}
func TestApprovalStopsOwnedPhaseBeforeRetry(t *testing.T) {
	k, id := reviewFixture(t)
	if e := os.MkdirAll(filepath.Join(k.Root, "upstream/elixir"), 0700); e != nil {
		t.Fatal(e)
	}
	fake := filepath.Join(k.Root, "fake-mise")
	script := `#!/bin/sh
for arg; do workflow="$arg"; done
root="$(dirname "$workflow")"
for task in "$root"/tasks/LAB-*.json; do id="$(basename "${task%.json}")"; done
mkdir -p "$root/logs/log"
printf 'error: Agent run failed for issue_id=%s issue_identifier=%s: {:approval_required, %%{}}\n' "$id" "$id" > "$root/logs/log/symphony.log.1"
sleep 5
touch "$root/unwanted-retry"
while true; do sleep 1; done
`
	if e := os.WriteFile(fake, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	k.Config.Mise = fake
	k.Config.Timeout = 60
	if e := k.worker(); e != nil {
		t.Fatal(e)
	}
	if k.state(id) != "PAUSED" {
		t.Fatal(k.state(id))
	}
	r, ok := k.currentResult(id)
	if !ok || r.Status != "blocked" || len(r.History) != 1 || !strings.Contains(r.History[0].Report.Summary, "without approval or retry") {
		t.Fatal(r, ok)
	}
	runs, e := filepath.Glob(filepath.Join(k.hist(id), "runs", "*"))
	if e != nil || len(runs) != 1 || exists(filepath.Join(runs[0], "unwanted-retry")) {
		t.Fatal("phase retried", runs, e)
	}
}
