package orchestrator

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// PhaseTrace is owned by the supervisor, not emitted by the model.
type PhaseTrace struct {
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	Outcome    string    `json:"outcome"`
}

type boardTask struct {
	ID             string
	Task           Task
	State, Profile string
	Phase          string
	Gates          []string
}
type boardStage struct {
	Phase                           string
	Round                           int
	Status                          string
	Started, Finished, LastActivity time.Time
	Event                           string
	Model                           Model
	Timeout                         int
}
type boardDetail struct {
	Task                 boardTask
	Stages               []boardStage
	LastActivity         time.Time
	Event, BlockedReason string
	Manual               bool
}

func fileTime(p string) time.Time {
	if info, e := os.Stat(p); e == nil {
		return info.ModTime()
	}
	return time.Time{}
}
func (k Kit) boardTasks() []boardTask {
	tasks := []boardTask{}
	for _, id := range k.ids() {
		t, e := k.task(id)
		if e != nil {
			continue
		}
		phase, _ := os.ReadFile(k.path(id, ".phase"))
		tasks = append(tasks, boardTask{ID: id, Task: t, State: k.visibleState(id), Profile: k.profileLabel(id, t), Phase: strings.TrimSpace(string(phase)), Gates: k.outstandingGates(id)})
	}
	return tasks
}
func stageName(phase string, n int) string {
	if phase == "plan" {
		return "PLAN"
	}
	return fmt.Sprintf("%s %d", strings.ToUpper(phase), n+1)
}
func stageOutcome(status string) string {
	switch status {
	case "ready":
		return "READY"
	case "candidate":
		return "CANDIDATE"
	case "approved":
		return "LOCAL OK"
	case "changes_required":
		return "CHANGES"
	case "blocked":
		return "BLOCKED"
	case "error":
		return "ERROR"
	default:
		return "PENDING"
	}
}
func runDirectory(history, phase string, n int) (string, time.Time) {
	prefix := fmt.Sprintf("%s-%d-", phase, n)
	dirs, _ := os.ReadDir(filepath.Join(history, "runs"))
	var latest string
	var started time.Time
	for _, d := range dirs {
		if !d.IsDir() || !strings.HasPrefix(d.Name(), prefix) {
			continue
		}
		ns, e := strconv.ParseInt(strings.TrimPrefix(d.Name(), prefix), 10, 64)
		if e != nil || ns <= 0 {
			continue
		}
		when := time.Unix(0, ns)
		if when.After(started) {
			latest = filepath.Join(history, "runs", d.Name())
			started = when
		}
	}
	return latest, started
}
func (k Kit) boardStage(task boardTask, phase string, n int, active string) boardStage {
	s := boardStage{Phase: phase, Round: n, Status: "PENDING"}
	if m, timeout, _, e := k.phasePreset(task.Task, task.ID, phase); e == nil {
		s.Model = m
		s.Timeout = timeout
	}
	history := k.hist(task.ID)
	checkpoint := filepath.Join(history, fmt.Sprintf("%s-%d.json", phase, n))
	var report Report
	hasReport := readJSON(checkpoint, &report) == nil && validate(phase, report) == nil
	reportTime := fileTime(checkpoint)
	run, started := runDirectory(history, phase, n)
	if run != "" {
		s.Started = started
		var trace PhaseTrace
		if readJSON(filepath.Join(run, "phase-trace.json"), &trace) == nil && !trace.StartedAt.IsZero() {
			s.Started = trace.StartedAt
			if !trace.FinishedAt.IsZero() && !trace.FinishedAt.Before(s.Started) {
				s.Finished = trace.FinishedAt
				s.Status = stageOutcome(trace.Outcome)
				s.LastActivity = s.Finished
				s.Event = "Phase ended: " + s.Status
			}
		}
		if s.Finished.IsZero() {
			// The runtime file's modification time is activity metadata, not
			// a model event or proof of progress. Never read its contents.
			s.LastActivity = fileTime(filepath.Join(run, "console.log"))
			if s.LastActivity.Before(s.Started) {
				s.LastActivity = s.Started
				s.Event = "Phase started"
			} else {
				s.Event = "Runtime output updated"
			}
		}
	}
	if hasReport && (run == "" || !reportTime.Before(s.Started)) {
		s.Status = stageOutcome(report.Status)
		if s.Finished.IsZero() && !s.Started.IsZero() {
			s.Finished = reportTime
		}
		if reportTime.After(s.LastActivity) {
			s.LastActivity = reportTime
		}
		s.Event = "Phase checkpoint recorded: " + s.Status
	} else if run != "" && s.Finished.IsZero() {
		// A previous blocked checkpoint is historical, not the outcome
		// of a later resumed run.
		if task.State == "WORKTREE" && strings.EqualFold(active, phase) {
			s.Status = "ACTIVE"
		} else if task.State == "PAUSED" {
			s.Status = "PAUSED"
		} else {
			s.Status = "INTERRUPTED"
		}
	}
	return s
}
func (k Kit) boardDetail(t boardTask) boardDetail {
	d := boardDetail{Task: t}
	active, _ := os.ReadFile(k.path(t.ID, ".phase"))
	d.Stages = append(d.Stages, k.boardStage(t, "plan", 0, string(active)))
	if t.Task.Mode != "plan" {
		rounds := 1
		var review Report
		if readJSON(filepath.Join(k.hist(t.ID), "review-0.json"), &review) == nil && review.Status == "changes_required" && validate("review", review) == nil {
			rounds = automaticRounds
		}
		var permit ReworkApproval
		if readJSON(filepath.Join(k.hist(t.ID), "rework-approval.json"), &permit) == nil && permit.Round == automaticRounds && terminalRework(permit.Previous) {
			rounds = maximumRounds
			d.Manual = true
		}
		for n := 0; n < rounds; n++ {
			d.Stages = append(d.Stages, k.boardStage(t, "execute", n, string(active)), k.boardStage(t, "review", n, string(active)))
		}
	}
	d.LastActivity = fileTime(k.path(t.ID, ".json"))
	d.Event = "Task metadata updated"
	if ms, e := strconv.ParseInt(strings.TrimPrefix(t.ID, "LAB-"), 16, 64); e == nil {
		created := time.UnixMilli(ms)
		if d.LastActivity.IsZero() || d.LastActivity.Sub(created) < time.Second {
			d.LastActivity = created
			d.Event = "Task queued"
		}
	}
	for _, stage := range d.Stages {
		if stage.LastActivity.After(d.LastActivity) {
			d.LastActivity = stage.LastActivity
			d.Event = stage.Event
		}
	}
	if r, ok := k.currentResult(t.ID); ok {
		if t.State == "PAUSED" {
			reason := r.Summary
			if reason == "" && len(r.History) > 0 {
				reason = r.History[len(r.History)-1].Report.Summary
			}
			d.BlockedReason = blockReason(reason)
			if when := fileTime(filepath.Join(k.hist(t.ID), "status.json")); when.After(d.LastActivity) {
				d.LastActivity = when
				d.Event = "Task paused"
			}
		} else if when := fileTime(k.path(t.ID, ".review")); when.After(d.LastActivity) {
			d.LastActivity = when
			d.Event = t.State
		}
	}
	return d
}

// Present controlled reasons, not arbitrary report/log text or absolute paths.
func blockReason(reason string) string {
	switch {
	case strings.HasPrefix(reason, "Codex requested operator approval"):
		return "Operator approval required; inspect task detail."
	case strings.HasPrefix(reason, "phase timeout"):
		return "Phase timed out; inspect task detail."
	case strings.HasPrefix(reason, "paused by operator"):
		return "Paused by operator."
	case strings.HasPrefix(reason, "out-of-scope changed path"):
		return "Out-of-scope changes detected; inspect diff."
	case strings.HasPrefix(reason, "auto plan did not justify"):
		return "Auto plan lacks complexity evidence."
	case strings.HasPrefix(reason, "invalid checkpoint"):
		return "Invalid checkpoint; inspect task detail."
	case strings.HasPrefix(reason, "Symphony exited"):
		return "Runtime stopped before a valid phase report."
	default:
		return "Local phase blocked; inspect task detail."
	}
}
