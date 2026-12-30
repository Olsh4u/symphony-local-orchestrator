package orchestrator

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func exists(p string) bool { _, e := os.Stat(p); return e == nil }
func readJSON(p string, v any) error {
	b, e := os.ReadFile(p)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}
func writeJSON(p string, v any) error {
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(p), ".tmp-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), p)
}
func (k Kit) path(id, ext string) string { return filepath.Join(k.Data, "tasks", id+ext) }
func (k Kit) work(id string) string      { return filepath.Join(k.Data, "workspaces", id) }
func (k Kit) hist(id string) string      { return filepath.Join(k.Data, "history", id) }
func (k Kit) task(id string) (Task, error) {
	var t Task
	if !idRE.MatchString(id) {
		return t, errors.New("invalid task id")
	}
	p := k.path(id, ".json")
	st, e := os.Lstat(p)
	if e != nil || !st.Mode().IsRegular() {
		return t, errors.New("unknown task")
	}
	e = readJSON(p, &t)
	if e == nil && !shaRE.MatchString(t.Base) {
		e = errors.New("invalid stored base")
	}
	return t, e
}
func (k Kit) ids() []string {
	paths, _ := filepath.Glob(filepath.Join(k.Data, "tasks", "LAB-*.json"))
	var ids []string
	for _, p := range paths {
		id := strings.TrimSuffix(filepath.Base(p), ".json")
		if idRE.MatchString(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}
func (k Kit) state(id string) string {
	switch {
	case exists(k.path(id, ".review")):
		return "REVIEW"
	case exists(k.path(id, ".paused")):
		return "PAUSED"
	case exists(filepath.Join(k.work(id), ".git")):
		return "WORKTREE"
	default:
		return "READY"
	}
}
func (k Kit) enqueue(track, desc, ref, mode, profile, title string) (string, error) {
	if !validProfile(profile) {
		return "", errors.New("invalid task profile")
	}
	repo, e := k.repo(track)
	if e != nil {
		return "", e
	}
	if strings.TrimSpace(desc) == "" || len(desc) > 16000 {
		return "", errors.New("task must contain 1–16000 bytes")
	}
	if ref == "" {
		ref = "HEAD"
	}
	if strings.HasPrefix(ref, "-") || strings.ContainsRune(ref, 0) {
		return "", errors.New("invalid base ref")
	}
	base, e := git(repo, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if e != nil || !shaRE.MatchString(base) {
		return "", errors.New("invalid base commit")
	}
	for _, phase := range phases {
		m := k.Config.Models[phase]
		if m.Model == "" || m.Model == "SET_AVAILABLE_MODEL" || !validEffort(m.Effort) {
			return "", fmt.Errorf("configure model and effort for %s", phase)
		}
	}
	id := fmt.Sprintf("LAB-%012x", time.Now().UnixMilli())
	for exists(k.path(id, ".json")) {
		time.Sleep(time.Millisecond)
		id = fmt.Sprintf("LAB-%012x", time.Now().UnixMilli())
	}
	if title != "" {
		if e = validateTitle(title); e != nil {
			return "", e
		}
		title = strings.TrimSpace(title)
	} else {
		title = taskTitle(Task{Description: desc})
	}
	timeout := k.Config.Timeout
	if timeout == 0 {
		timeout = 1200
	}
	t := Task{Title: title, Description: desc, Track: track, Base: base, Ref: ref, Models: k.Config.Models, Mode: mode, Profile: profile, Timeout: timeout, EvidencePolicy: evidencePolicyVersion}
	return id, writeJSON(k.path(id, ".json"), t)
}
func validEffort(s string) bool { return s == "low" || s == "medium" || s == "high" || s == "xhigh" }
func (k Kit) pause(id string) error {
	if _, e := k.task(id); e != nil {
		return e
	}
	if exists(k.path(id, ".review")) {
		return errors.New("already in review")
	}
	return os.WriteFile(k.path(id, ".paused"), nil, 0600)
}
func (k Kit) resume(id string) error {
	if _, e := k.task(id); e != nil {
		return e
	}
	if exists(k.path(id, ".review")) {
		return errors.New("already in review")
	}
	e := os.Remove(k.path(id, ".paused"))
	if e == nil || os.IsNotExist(e) {
		_ = os.Remove(k.path(id, ".phase"))
		return nil
	}
	return e
}
func (k Kit) promote(id string) error {
	t, e := k.task(id)
	if e != nil {
		return e
	}
	var r Result
	if t.Mode != "plan" || readJSON(k.path(id, ".review"), &r) != nil || r.Status != "planned" {
		return errors.New("only completed plan-only task can be promoted")
	}
	if e = writeJSON(filepath.Join(k.hist(id), "plan-only-final.json"), r); e != nil {
		return e
	}
	t.Mode = "auto"
	if e = writeJSON(k.path(id, ".json"), t); e != nil {
		return e
	}
	return os.Remove(k.path(id, ".review"))
}

// rework authorizes exactly one additional iteration, without changing any
// completed role checkpoint or the frozen plan.
func (k Kit) rework(id string) error {
	t, e := k.task(id)
	if e != nil {
		return e
	}
	if t.Mode == "plan" || exists(k.path(id, ".paused")) {
		return errors.New("only terminal changes_required may be reworked")
	}
	var previous Result
	if e = readJSON(k.path(id, ".review"), &previous); e != nil || !terminalRework(previous) {
		return errors.New("rework requires two completed changes_required rounds")
	}
	permit := filepath.Join(k.hist(id), "rework-approval.json")
	if exists(permit) {
		return errors.New("operator rework round already used or authorized")
	}
	if e = verifyCompleted(k.hist(id), previous); e != nil {
		return e
	}
	for _, phase := range []string{"execute", "review"} {
		if exists(filepath.Join(k.hist(id), fmt.Sprintf("%s-%d.json", phase, automaticRounds))) {
			return errors.New("additional round checkpoint already exists")
		}
	}
	actual, e := k.changed(id)
	if e != nil {
		return e
	}
	if e = checkScope(previous.History[0].Report.Paths, actual); e != nil {
		return e
	}
	approval := ReworkApproval{Round: automaticRounds, AuthorizedAt: time.Now().UTC().Format(time.RFC3339Nano), Previous: previous}
	// Exclusive authorization; concurrent invocations cannot grant extra rounds.
	f, e := os.OpenFile(permit, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	e = json.NewEncoder(f).Encode(approval)
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	_ = os.Remove(k.path(id, ".phase"))
	return os.Remove(k.path(id, ".review"))
}

func (k Kit) visibleState(id string) string {
	state := k.state(id)
	if state == "REVIEW" {
		var r Result
		if e := readJSON(k.path(id, ".review"), &r); e != nil {
			return "REVIEW:UNKNOWN"
		}
		switch r.Status {
		case "approved":
			return "LOCAL REVIEW"
		case "changes_required":
			return "CHANGES REQUIRED"
		case "planned":
			return "PLAN READY"
		default:
			return "REVIEW:UNKNOWN"
		}
	}
	return state
}

func (k Kit) currentResult(id string) (Result, bool) {
	var r Result
	if k.state(id) == "REVIEW" {
		e := readJSON(k.path(id, ".review"), &r)
		return r, e == nil
	}
	if k.state(id) == "PAUSED" {
		e := readJSON(filepath.Join(k.hist(id), "status.json"), &r)
		return r, e == nil
	}
	return r, false
}

func (k Kit) outstandingGates(id string) []string {
	var gates []string
	var plan Report
	if readJSON(filepath.Join(k.hist(id), "plan-0.json"), &plan) == nil && validate("plan", plan) == nil {
		gates = mergeGates(gates, plan.ReleaseGates)
	}
	for n := 0; n < maximumRounds; n++ {
		for _, phase := range []string{"execute", "review"} {
			var r Report
			if readJSON(filepath.Join(k.hist(id), fmt.Sprintf("%s-%d.json", phase, n)), &r) == nil && validate(phase, r) == nil {
				gates = mergeGates(gates, r.ReleaseGates)
			}
		}
	}
	if r, ok := k.currentResult(id); ok {
		gates = mergeGates(gates, r.ReleaseGates)
	}
	return gates
}
