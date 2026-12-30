package orchestrator

import (
	"errors"
	"fmt"
	"path/filepath"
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
	if r.Status == "blocked" {
		return nil
	}
	allowed := map[string][]string{"plan": {"ready"}, "execute": {"candidate"}, "review": {"approved", "changes_required"}}
	ok := false
	for _, s := range allowed[phase] {
		if s == r.Status {
			ok = true
		}
	}
	if !ok {
		return fmt.Errorf("invalid %s status", phase)
	}
	for _, xs := range [][]string{r.Steps, r.Checks, r.Paths, r.Findings} {
		if len(xs) > 20 {
			return errors.New("report contains too many items")
		}
		for _, s := range xs {
			if strings.TrimSpace(s) == "" || len(s) > 2000 {
				return errors.New("invalid report item")
			}
		}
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
func flow(history string, planOnly bool, runner func(string, int, []Entry) (Report, error), scope func([]string) error) (Result, error) {
	result := Result{}
	call := func(phase string, n int) (Report, error) {
		path := filepath.Join(history, fmt.Sprintf("%s-%d.json", phase, n))
		var r Report
		if readJSON(path, &r) != nil || r.Status == "blocked" {
			var e error
			r, e = runner(phase, n, result.History)
			if e != nil {
				return r, e
			}
			if e = validate(phase, r); e != nil {
				return r, e
			}
			if e = writeJSON(path, r); e != nil {
				return r, e
			}
		} else if e := validate(phase, r); e != nil {
			return r, e
		}
		result.History = append(result.History, Entry{phase, n, r})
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
	for n := 0; n < 2; n++ {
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
