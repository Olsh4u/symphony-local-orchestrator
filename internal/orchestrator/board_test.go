package orchestrator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixtureRun(t *testing.T, k Kit, id, phase string, n int, start, finish time.Time, outcome string, trace bool) string {
	t.Helper()
	path := filepath.Join(k.hist(id), "runs", fmt.Sprintf("%s-%d-%d", phase, n, start.UnixNano()))
	if e := os.MkdirAll(path, 0700); e != nil {
		t.Fatal(e)
	}
	if trace {
		if e := writeJSON(filepath.Join(path, "phase-trace.json"), PhaseTrace{StartedAt: start, FinishedAt: finish, Outcome: outcome}); e != nil {
			t.Fatal(e)
		}
	}
	// This is deliberately sensitive-looking data; board must not read/echo it.
	log := filepath.Join(path, "console.log")
	if e := os.WriteFile(log, []byte("DO-NOT-SHOW-RAW-RUNTIME password: synthetic-private-value"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Chtimes(log, start.Add(time.Second), start.Add(time.Second)); e != nil {
		t.Fatal(e)
	}
	return path
}
func fixtureCheckpoint(t *testing.T, k Kit, id, phase string, n int, r Report, when time.Time) {
	t.Helper()
	p := filepath.Join(k.hist(id), fmt.Sprintf("%s-%d.json", phase, n))
	if e := writeJSON(p, r); e != nil {
		t.Fatal(e)
	}
	if e := os.Chtimes(p, when, when); e != nil {
		t.Fatal(e)
	}
}
func TestBoardSnapshotActiveRetryAndRealTiming(t *testing.T) {
	k, id := reviewFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-time.Minute)
	finish := start.Add(12 * time.Second)
	fixtureRun(t, k, id, "plan", 0, start, finish, "ready", true)
	plan := Report{Status: "ready", Summary: "plan", Steps: []string{"edit"}, Checks: []string{"test"}, Paths: []string{"a.txt"}, Complexity: "quick", ComplexityReason: "single fixture file"}
	fixtureCheckpoint(t, k, id, "plan", 0, plan, finish)
	oldStart := finish.Add(time.Second)
	oldFinish := oldStart.Add(5 * time.Second)
	fixtureRun(t, k, id, "execute", 0, oldStart, oldFinish, "blocked", true)
	fixtureCheckpoint(t, k, id, "execute", 0, Report{Status: "blocked", Summary: "old blocker"}, oldFinish)
	retryStart := oldFinish.Add(time.Second)
	fixtureRun(t, k, id, "execute", 0, retryStart, time.Time{}, "running", true)
	if e := os.WriteFile(k.path(id, ".phase"), []byte("EXECUTE"), 0600); e != nil {
		t.Fatal(e)
	}
	task := k.boardTasks()[0]
	d := k.boardDetail(task)
	if d.Task.Profile != "auto/quick" || len(d.Stages) != 3 || d.Manual {
		t.Fatal(d)
	}
	if d.Stages[0].Status != "READY" || d.Stages[0].Finished.Sub(d.Stages[0].Started) != 12*time.Second {
		t.Fatal(d.Stages[0])
	}
	if d.Stages[1].Status != "ACTIVE" || !d.Stages[1].Started.Equal(retryStart) || !strings.Contains(stageTime(d.Stages[1], now), now.Sub(retryStart).String()) {
		t.Fatal(d.Stages[1])
	}
	if d.Stages[1].Model.Effort != "low" {
		t.Fatal("selected effective budget missing", d.Stages[1])
	}
	if e := k.pause(id); e != nil {
		t.Fatal(e)
	}
	d = k.boardDetail(k.boardTasks()[0])
	if d.Stages[1].Status != "PAUSED" {
		t.Fatal("paused retry shown active", d.Stages[1])
	}
}
func TestBoardLegacyTimingAndRoundGraph(t *testing.T) {
	k, id := reviewFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-time.Minute)
	finish := start.Add(9 * time.Second)
	fixtureRun(t, k, id, "plan", 0, start, time.Time{}, "", false)
	plan := Report{Status: "ready", Summary: "plan", Steps: []string{"edit"}, Checks: []string{"test"}, Paths: []string{"a.txt"}, Complexity: "standard", ComplexityReason: "fixture dependency"}
	fixtureCheckpoint(t, k, id, "plan", 0, plan, finish)
	execReport := Report{Status: "candidate", Summary: "candidate", Checks: []string{"local check"}, ReleaseGates: []string{"Production smoke not run"}}
	reviewReport := Report{Status: "changes_required", Summary: "defect", Findings: []string{"local defect"}}
	fixtureCheckpoint(t, k, id, "execute", 0, execReport, finish.Add(time.Second))
	fixtureCheckpoint(t, k, id, "review", 0, reviewReport, finish.Add(2*time.Second))
	d := k.boardDetail(k.boardTasks()[0])
	if len(d.Stages) != 5 || d.Manual || d.Stages[0].Finished.Sub(d.Stages[0].Started) != 9*time.Second {
		t.Fatal(d)
	}
	fixtureCheckpoint(t, k, id, "execute", 1, execReport, finish.Add(3*time.Second))
	fixtureCheckpoint(t, k, id, "review", 1, reviewReport, finish.Add(4*time.Second))
	prior := Result{Status: "changes_required", History: []Entry{{"plan", 0, plan}, {"execute", 0, execReport}, {"review", 0, reviewReport}, {"execute", 1, execReport}, {"review", 1, reviewReport}}}
	if e := writeJSON(k.path(id, ".review"), prior); e != nil {
		t.Fatal(e)
	}
	if e := k.rework(id); e != nil {
		t.Fatal(e)
	}
	d = k.boardDetail(k.boardTasks()[0])
	if len(d.Stages) != 7 || !d.Manual || d.Stages[5].Status != "PENDING" || len(d.Task.Gates) != 1 {
		t.Fatal(d)
	}
}
func TestBoardViewportAndSafeDetails(t *testing.T) {
	tasks := []boardTask{}
	for i := 0; i < 30; i++ {
		tasks = append(tasks, boardTask{ID: fmt.Sprintf("LAB-%012x", i), Task: Task{Title: strings.Repeat("長い文章", 20), Track: "fixture"}, State: "WORKTREE", Profile: "auto/quick"})
	}
	chosen := tasks[15]
	chosen.State = "PAUSED"
	chosen.Gates = []string{"Production smoke not run", "password: synthetic-private-value"}
	tasks[15] = chosen
	now := time.Now()
	d := boardDetail{Task: chosen, BlockedReason: blockReason("Codex requested operator approval; path: /absolute/synthetic/path"), LastActivity: now, Event: "Task paused", Stages: []boardStage{{Phase: "plan", Status: "READY", Started: now.Add(-time.Minute), Finished: now.Add(-time.Second)}, {Phase: "execute", Status: "PAUSED"}, {Phase: "review", Status: "PENDING"}}}
	for _, size := range [][2]int{{24, 100}, {15, 40}, {7, 18}, {1, 2}} {
		screen, _ := renderBoard(tasks, 15, 0, size[0], size[1], d, now, false, false, boardFilter{}, len(tasks))
		lines := strings.Split(screen, "\n")
		if len(lines) > size[0] {
			t.Fatal("viewport overflow", size, len(lines))
		}
		for _, line := range lines {
			if displayWidth(line) > size[1] {
				t.Fatal("line wraps", size, line)
			}
		}
		if size[1] >= 40 && !strings.Contains(screen, chosen.ID) {
			t.Fatal("selected task not visible", screen)
		}
	}
	screen, _ := renderBoard(tasks, 15, 0, 40, 100, d, now, true, false, boardFilter{}, len(tasks))
	if !strings.Contains(screen, "Operator approval required") || !strings.Contains(screen, "Production smoke not run") || strings.Contains(screen, "synthetic-private-value") || strings.Contains(screen, "/absolute/synthetic/path") {
		t.Fatal(screen)
	}
	if strings.Contains(screen, "DO-NOT-SHOW-RAW-RUNTIME") {
		t.Fatal("runtime content echoed")
	}
	if strings.Contains(clip("hello\x1b[31m\u202e", 15), "\x1b") {
		t.Fatal("control escaped")
	}
	_, off := renderBoard(tasks, 15, 999, 15, 50, d, now, true, false, boardFilter{}, len(tasks))
	if off == 999 || off <= 0 {
		t.Fatal(off)
	}
}
func TestBoardArrowKeys(t *testing.T) {
	var k boardKeys
	for _, b := range []byte{27, '['} {
		if k.action(b) != 0 {
			t.Fatal("partial sequence acted")
		}
	}
	if k.action('A') != 'k' {
		t.Fatal("up")
	}
	for _, b := range []byte{27, '['} {
		k.action(b)
	}
	if k.action('B') != 'j' || k.action('q') != 'q' || k.action('\r') != 's' || k.action('\n') != 's' {
		t.Fatal("down/quit")
	}
}

func TestSessionLayoutOverviewAndToggle(t *testing.T) {
	tasks := []boardTask{
		{ID: "LAB-000000000001", Task: Task{Title: "Completed example task", Track: "demo"}, State: "LOCAL REVIEW", Profile: "quick"},
		{ID: "LAB-000000000002", Task: Task{Title: "Paused example task", Track: "demo"}, State: "PAUSED", Profile: "standard"},
		{ID: "LAB-000000000003", Task: Task{Title: "Synthetic example of improving the settings panel with a compact layout", Track: "demo"}, State: "WORKTREE", Profile: "auto/quick", Gates: []string{"Production smoke not run"}},
		{ID: "LAB-000000000004", Task: Task{Title: "Queue next example", Track: "demo"}, State: "READY", Profile: "auto/triage"},
	}
	tasks = orderedSessions(tasks)
	if tasks[0].State != "WORKTREE" || tasks[1].State != "READY" || tasks[2].State != "PAUSED" || tasks[3].State != "LOCAL REVIEW" {
		t.Fatal("wrong grouping", tasks)
	}
	now := time.Date(2026, 1, 1, 12, 0, 40, 0, time.Local)
	d := boardDetail{Task: tasks[0], LastActivity: now.Add(-time.Second), Event: "Runtime output updated", Stages: []boardStage{
		{Phase: "plan", Status: "READY", Started: now.Add(-40 * time.Second), Finished: now.Add(-28 * time.Second), Model: Model{"synthetic", "low"}, Timeout: 180},
		{Phase: "execute", Status: "ACTIVE", Started: now.Add(-23 * time.Second), Model: Model{"synthetic", "low"}, Timeout: 180},
		{Phase: "review", Status: "PENDING", Model: Model{"synthetic", "low"}, Timeout: 180},
	}}
	overview, _ := renderBoard(tasks, 0, 0, 35, 140, d, now, false, false, boardFilter{}, len(tasks))
	for _, want := range []string{"SESSIONS  1/4", "ACTIVE", "QUEUED", "PAUSED", "COMPLETED", "ACTIVE ROLE  EXECUTE 1  |  23s elapsed", "OUTCOME", "SESSION ACTIVITY", "PLAN — READY (12s)", "EXECUTE 1 started", "1 unverified release gate(s)"} {
		if !strings.Contains(overview, want) {
			t.Fatal("overview omitted", want, overview)
		}
	}
	for _, absent := range []string{"ROLE GRAPH", "Production smoke not run", "synthetic / low / max 180s", "start/duration unavailable", "EXECUTE 1 [ACTIVE]"} {
		if strings.Contains(overview, absent) {
			t.Fatal("overview cluttered", absent)
		}
	}
	// In a wide terminal the sidebar and selected session are simultaneous.
	if !strings.Contains(overview, " | SESSION  "+tasks[0].ID) {
		t.Fatal("no two-panel layout", overview)
	}
	if strings.Index(overview, "PLAN — READY") > strings.Index(overview, "EXECUTE 1 started") {
		t.Fatal("events not chronological")
	}
	detail, _ := renderBoard(tasks, 0, 0, 35, 140, d, now, true, false, boardFilter{}, len(tasks))
	for _, want := range []string{"ROLE GRAPH", "Production smoke not run", "synthetic / low / max 180s", "EXECUTE 1 [ACTIVE]"} {
		if !strings.Contains(detail, want) {
			t.Fatal("toggle lost detail", want, detail)
		}
	}
	narrow, _ := renderBoard(tasks, 0, 0, 18, 72, d, now, false, false, boardFilter{}, len(tasks))
	if strings.Contains(narrow, "Completed example task") || !strings.Contains(narrow, "ACTIVE ROLE") || !strings.Contains(narrow, "SESSION  "+tasks[0].ID) {
		t.Fatal("narrow overview should be single selected session", narrow)
	}
	picker, _ := renderBoard(tasks, 0, 0, 18, 72, d, now, false, true, boardFilter{}, len(tasks))
	if !strings.Contains(picker, "SESSIONS  1/4") || !strings.Contains(picker, "Paused example task") || strings.Contains(picker, "ACTIVE ROLE") {
		t.Fatal("narrow picker not isolated", picker)
	}
	for _, screen := range []struct {
		s          string
		rows, cols int
	}{{overview, 35, 140}, {detail, 35, 140}, {narrow, 18, 72}, {picker, 18, 72}} {
		lines := strings.Split(screen.s, "\n")
		if len(lines) > screen.rows {
			t.Fatal("height overflow")
		}
		for _, line := range lines {
			if displayWidth(line) > screen.cols {
				t.Fatal("width overflow", line)
			}
		}
	}
	t.Log("synthetic wide overview:\n" + overview)
}
