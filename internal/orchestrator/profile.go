package orchestrator

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

func validProfile(p string) bool {
	return p == "auto" || p == "quick" || p == "standard" || p == "deep"
}
func selectedProfile(t Task, phase string, plan Report) string {
	if t.Profile == "" {
		return "configured"
	} // legacy tasks keep their original effort
	if t.Profile != "auto" {
		return t.Profile
	}
	if phase == "plan" {
		return "quick"
	}
	if plan.Complexity != "" && plan.Complexity != "auto" && validProfile(plan.Complexity) && strings.TrimSpace(plan.ComplexityReason) != "" {
		return plan.Complexity
	}
	// Missing evidence never increases a new auto task's budget.
	return "unclassified"
}

func phasePreset(t Task, phase string, plan Report, fallbackTimeout int) (Model, int, string, error) {
	m := t.Models[phase]
	if m.Model == "" || !validEffort(m.Effort) {
		return Model{}, 0, "", errors.New("invalid role model")
	}
	timeout := t.Timeout
	if timeout == 0 {
		timeout = fallbackTimeout
	}
	if timeout == 0 {
		timeout = 1200
	}
	if timeout < 60 || timeout > 10800 {
		return Model{}, 0, "", errors.New("invalid frozen phase timeout")
	}
	profile := selectedProfile(t, phase, plan)
	effortCap := ""
	switch profile {
	case "quick":
		effortCap = "low"
		timeout = min(timeout, 180)
	case "standard":
		effortCap = "high"
		timeout = min(timeout, 600)
	case "deep", "configured": // never exceed configured model/effort/time
	case "unclassified":
		return Model{}, 0, "", errors.New("auto plan did not justify a complexity preset")
	default:
		return Model{}, 0, "", errors.New("invalid task profile")
	}
	if effortCap != "" {
		levels := []string{"low", "medium", "high", "xhigh"}
		if slices.Index(levels, m.Effort) > slices.Index(levels, effortCap) {
			m.Effort = effortCap
		}
	}
	return m, timeout, profile, nil
}

func (k Kit) phasePreset(t Task, id, phase string) (Model, int, string, error) {
	var plan Report
	if t.Profile == "auto" && phase != "plan" {
		if e := readJSON(filepath.Join(k.hist(id), "plan-0.json"), &plan); e != nil || plan.Status != "ready" || validate("plan", plan) != nil {
			return Model{}, 0, "", errors.New("auto profile requires a valid completed plan")
		}
	}
	return phasePreset(t, phase, plan, k.Config.Timeout)
}

func (k Kit) profileLabel(id string, t Task) string {
	if t.Profile != "auto" {
		if t.Profile == "" {
			return "configured"
		}
		return t.Profile
	}
	var plan Report
	if readJSON(filepath.Join(k.hist(id), "plan-0.json"), &plan) != nil || plan.Status != "ready" || validate("plan", plan) != nil {
		return "auto/triage"
	}
	return "auto/" + selectedProfile(t, "execute", plan)
}

// parseSubmission supports an optional base plus a single explicit profile.
// Existing add/plan invocations with only a base remain valid.
func parseSubmission(a []string) (string, string, error) {
	base, profile := "HEAD", "auto"
	seenBase, seenProfile := false, false
	for i := 0; i < len(a); i++ {
		s := a[i]
		if s == "--profile" || strings.HasPrefix(s, "--profile=") {
			if seenProfile {
				return "", "", errors.New("duplicate profile")
			}
			seenProfile = true
			if s == "--profile" {
				i++
				if i >= len(a) {
					return "", "", errors.New("missing profile")
				}
				profile = a[i]
			} else {
				profile = strings.TrimPrefix(s, "--profile=")
			}
			if !validProfile(profile) {
				return "", "", fmt.Errorf("invalid profile %q; use auto, quick, standard, or deep", profile)
			}
		} else {
			if seenBase || strings.HasPrefix(s, "-") {
				return "", "", errors.New("expected one base ref and optional --profile")
			}
			base = s
			seenBase = true
		}
	}
	return base, profile, nil
}
