package orchestrator

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFlow(t *testing.T) {
	history := t.TempDir()
	calls := []string{}
	runner := func(p string, n int, prior []Entry) (Report, error) {
		calls = append(calls, fmt.Sprintf("%s-%d", p, n))
		switch p {
		case "plan":
			return Report{Status: "ready", Summary: "plan", Steps: []string{"edit"}, Checks: []string{"test"}, Paths: []string{"src/"}}, nil
		case "execute":
			return Report{Status: "candidate", Summary: "implementation", Checks: []string{"tested"}}, nil
		default:
			if n == 0 {
				return Report{Status: "changes_required", Summary: "review", Findings: []string{"fix"}}, nil
			}
			return Report{Status: "approved", Summary: "verified"}, nil
		}
	}
	scope := func(paths []string) error { return checkScope(paths, []string{"src/a.go"}) }
	r, e := flow(history, true, runner, scope)
	if e != nil || r.Status != "planned" {
		t.Fatal(r, e)
	}
	r, e = flow(history, false, runner, scope)
	if e != nil || r.Status != "approved" {
		t.Fatal(r, e)
	}
	if strings.Join(calls, ",") != "plan-0,execute-0,review-0,execute-1,review-1" {
		t.Fatal(calls)
	}
	if checkScope([]string{"src/"}, []string{"src/a", "src-old/b"}) == nil {
		t.Fatal("prefix escaped")
	}
	if validate("plan", Report{Status: "ready", Summary: "x", Steps: []string{"x"}, Checks: []string{"x"}, Paths: []string{"../outside"}}) == nil {
		t.Fatal("unsafe path")
	}
}
func TestGitIsolation(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	repo := filepath.Join(root, "repo")
	if e := os.Mkdir(repo, 0700); e != nil {
		t.Fatal(e)
	}
	cmd := func(args ...string) string {
		t.Helper()
		x, e := git(repo, args...)
		if e != nil {
			t.Fatal(e)
		}
		return x
	}
	cmd("init", "-b", "main")
	os.WriteFile(filepath.Join(repo, "original.txt"), []byte("base"), 0600)
	cmd("add", ".")
	cmd("-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-m", "base")
	base := cmd("rev-parse", "HEAD")
	models := map[string]Model{}
	for _, p := range phases {
		models[p] = Model{"test", "high"}
	}
	k := Kit{Root: root, Data: filepath.Join(root, "data"), Config: Config{Repositories: map[string]string{"demo": repo}, Models: models}}
	id, e := k.enqueue("demo", "test changes", "HEAD", "auto", "auto", "")
	if e != nil {
		t.Fatal(e)
	}
	if e = k.prepare(id); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(k.work(id), "original.txt"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(k.work(id), "new.txt"), []byte("new"), 0600); e != nil {
		t.Fatal(e)
	}
	paths, e := k.changed(id)
	if e != nil || strings.Join(paths, ",") != "new.txt,original.txt" {
		t.Fatal(paths, e)
	}
	if cmd("rev-parse", "HEAD") != base || cmd("status", "--porcelain") != "" {
		t.Fatal("main checkout changed")
	}
	if e = k.pause(id); e != nil || k.state(id) != "PAUSED" {
		t.Fatal(e)
	}
	if e = k.resume(id); e != nil || k.state(id) != "WORKTREE" {
		t.Fatal(e)
	}
}
func TestRolePolicy(t *testing.T) {
	k := Kit{Data: t.TempDir()}
	for _, role := range phases {
		s, e := k.workflow("/tmp/inbox", role)
		if e != nil {
			t.Fatal(e)
		}
		want := "read-only"
		if role == "execute" {
			want = "workspace-write"
		}
		if !strings.Contains(s, "thread_sandbox: "+want) || !strings.Contains(s, "local_review") || !strings.Contains(s, "AGENTS.md") {
			t.Fatal(role, s)
		}
	}
}

func TestWorkerSyntheticRuntime(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	repo := filepath.Join(root, "repo")
	os.Mkdir(repo, 0700)
	cmd := func(args ...string) {
		t.Helper()
		if _, e := git(repo, args...); e != nil {
			t.Fatal(e)
		}
	}
	cmd("init", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("base"), 0600)
	cmd("add", ".")
	cmd("-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-m", "base")
	os.MkdirAll(filepath.Join(root, "upstream/elixir"), 0700)
	fake := filepath.Join(root, "fake-mise")
	body := `#!/bin/sh
for arg; do workflow="$arg"; done
inbox="$(dirname "$workflow")/tasks"
for task in "$inbox"/LAB-*.json; do mark="${task%.json}.review"; id="$(basename "${task%.json}")"; done
case "$ORCH_PHASE" in
plan) test "$(cat "$ORCHESTRATOR_DATA/workspaces/$id/a.txt")" = base || exit 1; printf '%s' '{"status":"ready","summary":"Plan","steps":["Edit file"],"checks":["Check file"],"paths":["a.txt","new.txt"],"complexity":"quick","complexity_reason":"Two fixture text files and direct verification","evidence":{"kind":"other","contract":"Synthetic fixture changes only","before":{"command":"cat a.txt","outcome":"pass","result":"base"}}}' > "$mark";;
execute) printf 'changed' > "$ORCHESTRATOR_DATA/workspaces/$id/a.txt"; printf 'new' > "$ORCHESTRATOR_DATA/workspaces/$id/new.txt"; grep -Fx changed "$ORCHESTRATOR_DATA/workspaces/$id/a.txt" >/dev/null || exit 1; printf '%s' '{"status":"candidate","summary":"Candidate","checks":["Synthetic check"],"evidence":{"kind":"other","contract":"Synthetic fixture changes only","after":{"command":"grep changed a.txt","outcome":"pass","result":"changed"}}}' > "$mark";;
review) git -C "$ORCHESTRATOR_DATA/workspaces/$id" diff --check || exit 1; printf '%s' '{"status":"approved","summary":"Synthetic review","findings":[],"evidence":{"kind":"other","contract":"Synthetic fixture changes only","after":{"command":"git diff --check","outcome":"pass","result":"no whitespace errors"},"review":"Actual diff matches synthetic scope"}}' > "$mark";;
esac
while true; do sleep 1; done
`
	if e = os.WriteFile(fake, []byte(body), 0700); e != nil {
		t.Fatal(e)
	}
	models := map[string]Model{}
	for _, p := range phases {
		models[p] = Model{"test", "high"}
	}
	k := Kit{Root: root, Data: filepath.Join(root, "data"), Config: Config{Repositories: map[string]string{"demo": repo}, Models: models, Mise: fake, Timeout: 60}}
	id, e := k.enqueue("demo", "synthetic task", "HEAD", "auto", "auto", "")
	if e != nil {
		t.Fatal(e)
	}
	if e = k.worker(); e != nil {
		t.Fatal(e)
	}
	var r Result
	if e = readJSON(k.path(id, ".review"), &r); e != nil || r.Status != "approved" || len(r.History) != 3 {
		t.Fatal(r, e)
	}
	traces, e := filepath.Glob(filepath.Join(k.hist(id), "runs", "*", "phase-trace.json"))
	if e != nil || len(traces) != 3 {
		t.Fatal("worker trace missing", traces, e)
	}
	for _, p := range traces {
		var trace PhaseTrace
		if e = readJSON(p, &trace); e != nil || trace.StartedAt.IsZero() || trace.FinishedAt.Before(trace.StartedAt) || trace.Outcome == "running" {
			t.Fatal(trace, e)
		}
	}
	paths, e := k.changed(id)
	if e != nil || strings.Join(paths, ",") != "a.txt,new.txt" {
		t.Fatal(paths, e)
	}
	status, e := git(repo, "status", "--porcelain")
	if e != nil || status != "" {
		t.Fatal("main checkout touched", status, e)
	}
}

func TestWorkflowCommandIsOneQuotedScalar(t *testing.T) {
	k := Kit{Data: t.TempDir()}
	w, e := k.workflow("/tmp/inbox", "plan")
	if e != nil {
		t.Fatal(e)
	}
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	for _, line := range strings.Split(w, "\n") {
		if strings.HasPrefix(line, "  command: ") {
			value, e := strconv.Unquote(strings.TrimPrefix(line, "  command: "))
			if e != nil || value != shell(self)+" app-server" {
				t.Fatal("command must be one quoted YAML scalar", line, e)
			}
			return
		}
	}
	t.Fatal("missing command")
}

func TestStoppedPhaseDoesNotLaunchAndCompletedReportSurvives(t *testing.T) {
	k := Kit{Data: t.TempDir()}
	if e := os.WriteFile(filepath.Join(k.Data, "STOP"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	r, e := k.runPhase("LAB-000000000000", "execute", 0, nil)
	if e != nil || r.Status != "blocked" || r.Summary != "paused by operator" {
		t.Fatal(r, e)
	}
	mark := filepath.Join(k.Data, "phase.review")
	ready := Report{Status: "ready", Summary: "real report", Steps: []string{"change"}, Checks: []string{"verify"}, Paths: []string{"a.txt"}}
	if e = writeJSON(mark, ready); e != nil {
		t.Fatal(e)
	}
	if out, ok := completedReport(mark, "plan"); !ok || out.Status != "ready" {
		t.Fatal(out, ok)
	}
}
