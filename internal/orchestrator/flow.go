package orchestrator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

func validPath(p string) bool {
	p = strings.TrimSuffix(p, "/")
	return p != "" && p != "." && !filepath.IsAbs(p) && !strings.ContainsRune(p, 0) && filepath.Clean(p) == p && !strings.HasPrefix(p, "../") && p != ".." && p != ".git" && !strings.HasPrefix(p, ".git/")
}
func validate(phase string, r Report) error {
	if strings.TrimSpace(r.Summary) == "" || len(r.Summary) > 8000 {
		return errors.New("missing or oversized summary")
	}
	allowed := map[string][]string{"plan": {"ready"}, "execute": {"candidate"}, "review": {"approved", "changes_required"}}
	ok := r.Status == "blocked" && slices.Contains(phases, phase)
	for _, s := range allowed[phase] {
		if s == r.Status {
			ok = true
		}
	}
	if !ok {
		return fmt.Errorf("invalid %s status", phase)
	}
	for _, xs := range [][]string{r.Steps, r.Checks, r.Paths, r.Findings, r.ReleaseGates} {
		if len(xs) > 20 {
			return errors.New("report contains too many items")
		}
		for _, s := range xs {
			if strings.TrimSpace(s) == "" || len(s) > 2000 {
				return errors.New("invalid report item")
			}
		}
	}
	if r.Complexity != "" || r.ComplexityReason != "" {
		if phase != "plan" || r.Complexity == "auto" || !validProfile(r.Complexity) || strings.TrimSpace(r.ComplexityReason) == "" || len(r.ComplexityReason) > 2000 {
			return errors.New("complexity selection requires a valid plan preset and concrete reason")
		}
	}
	if phase == "plan" && len(r.ReleaseGates) != 0 {
		return errors.New("release gates belong to execution or review reports")
	}
	if e := validEvidence(phase, r, false); e != nil {
		return e
	}
	if r.Status == "blocked" {
		return nil
	}
	if phase == "plan" {
		if len(r.Steps) == 0 || len(r.Checks) == 0 || len(r.Paths) == 0 {
			return errors.New("plan must identify steps, checks, and expected paths")
		}
		for _, p := range r.Paths {
			if !validPath(p) {
				return fmt.Errorf("invalid planned path: %q", p)
			}
		}
	}
	if phase == "execute" && len(r.Checks) == 0 {
		return errors.New("executor must report checks")
	}
	if phase == "review" && r.Status == "changes_required" && len(r.Findings) == 0 {
		return errors.New("review must identify findings")
	}
	return nil
}
func checkScope(planned, actual []string) error {
	for _, p := range actual {
		ok := false
		for _, a := range planned {
			if a == p || (strings.HasSuffix(a, "/") && strings.HasPrefix(p, a)) {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("out-of-scope changed path: %s", p)
		}
	}
	return nil
}
func mergeGates(existing, incoming []string) []string {
	for _, gate := range incoming {
		gate = strings.TrimSpace(gate)
		if !slices.Contains(existing, gate) {
			existing = append(existing, gate)
		}
	}
	return existing
}

func roundLimit(history string) (int, error) {
	var permit ReworkApproval
	e := readJSON(filepath.Join(history, "rework-approval.json"), &permit)
	if os.IsNotExist(e) {
		return automaticRounds, nil
	}
	if e != nil || permit.Round != automaticRounds || permit.AuthorizedAt == "" || !terminalRework(permit.Previous) {
		return 0, errors.New("invalid operator rework checkpoint")
	}
	if e = verifyCompleted(history, permit.Previous); e != nil {
		return 0, e
	}
	return maximumRounds, nil
}

func verifyCompleted(history string, previous Result) error {
	for _, entry := range previous.History {
		var persisted Report
		if e := readJSON(filepath.Join(history, fmt.Sprintf("%s-%d.json", entry.Phase, entry.Iteration)), &persisted); e != nil || !reflect.DeepEqual(persisted, entry.Report) {
			return errors.New("completed checkpoint missing or changed")
		}
	}
	return nil
}

func terminalRework(r Result) bool {
	if r.Status != "changes_required" || len(r.History) != 1+2*automaticRounds {
		return false
	}
	for i, entry := range r.History {
		expected, round, status := "plan", 0, "ready"
		if i > 0 {
			round = (i - 1) / 2
			if i%2 == 1 {
				expected, status = "execute", "candidate"
			} else {
				expected, status = "review", "changes_required"
			}
		}
		if entry.Phase != expected || entry.Iteration != round || entry.Report.Status != status || validate(expected, entry.Report) != nil {
			return false
		}
	}
	return true
}

func flow(history string, planOnly bool, runner func(string, int, []Entry) (Report, error), scope func([]string) error) (Result, error) {
	return flowWithPolicy(history, planOnly, runner, scope, nil)
}

func flowWithPolicy(history string, planOnly bool, runner func(string, int, []Entry) (Report, error), scope func([]string) error, policy func(string, Report, []Entry) error) (Result, error) {
	result := Result{}
	limit, e := roundLimit(history)
	if e != nil {
		return result, e
	}
	call := func(phase string, n int) (Report, error) {
		path := filepath.Join(history, fmt.Sprintf("%s-%d.json", phase, n))
		var r Report
		readErr := readJSON(path, &r)
		if readErr != nil && !os.IsNotExist(readErr) {
			return r, fmt.Errorf("invalid checkpoint %s: %w", filepath.Base(path), readErr)
		}
		if readErr == nil {
			if e := validate(phase, r); e != nil {
				return r, e
			}
			if policy != nil {
				if e := policy(phase, r, result.History); e != nil {
					return r, e
				}
			}
			result.ReleaseGates = mergeGates(result.ReleaseGates, r.ReleaseGates)
		}
		if os.IsNotExist(readErr) || r.Status == "blocked" {
			oldGates := r.ReleaseGates
			var e error
			r, e = runner(phase, n, result.History)
			if e != nil {
				return r, e
			}
			r.ReleaseGates = mergeGates(oldGates, r.ReleaseGates)
			if e = validate(phase, r); e != nil {
				return r, e
			}
			if policy != nil {
				if e = policy(phase, r, result.History); e != nil {
					return r, e
				}
			}
			if e = writeJSON(path, r); e != nil {
				return r, e
			}
		} else if e := validate(phase, r); e != nil {
			return r, e
		}
		result.History = append(result.History, Entry{phase, n, r})
		result.ReleaseGates = mergeGates(result.ReleaseGates, r.ReleaseGates)
		return r, nil
	}
	p, e := call("plan", 0)
	if e != nil {
		return result, e
	}
	if p.Status == "blocked" {
		result.Status = "blocked"
		return result, nil
	}
	if planOnly {
		result.Status = "planned"
		return result, nil
	}
	for n := 0; n < limit; n++ {
		if n > 0 {
			if e = scope(p.Paths); e != nil {
				return result, e
			}
		}
		r, e := call("execute", n)
		if e != nil {
			return result, e
		}
		if r.Status == "blocked" {
			result.Status = "blocked"
			return result, nil
		}
		if e = scope(p.Paths); e != nil {
			return result, e
		}
		v, e := call("review", n)
		if e != nil {
			return result, e
		}
		if v.Status != "changes_required" {
			result.Status = v.Status
			return result, nil
		}
	}
	result.Status = "changes_required"
	return result, nil
}
