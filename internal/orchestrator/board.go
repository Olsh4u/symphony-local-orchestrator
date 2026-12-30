package orchestrator

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}
func phaseBadge(state, active, phase, previous string) string {
	if state == "WORKTREE" && strings.EqualFold(active, phase) {
		if previous != "" {
			return "RUNNING; last: " + previous
		}
		return "RUNNING"
	}
	return previous
}
func (k Kit) board(interactive bool) error {
	if !interactive {
		for _, id := range k.ids() {
			t, e := k.task(id)
			if e != nil {
				continue
			}
			p, _ := os.ReadFile(k.path(id, ".phase"))
			fmt.Printf("%-16s %-17s %-10s %-12s %-13s gates:%d %s\n", id, k.visibleState(id), clean(string(p)), t.Track, k.profileLabel(id, t), len(k.outstandingGates(id)), clean(t.Title))
		}
		return nil
	}
	term, e := os.Stdin.Stat()
	if e != nil || term.Mode()&os.ModeCharDevice == 0 {
		return k.board(false)
	}
	// No TUI dependency: stty switches input to single-key mode; restores on exit.
	c := exec.Command("stty", "-g")
	c.Stdin = os.Stdin
	b, e := c.Output()
	if e != nil {
		return e
	}
	c = exec.Command("stty", "-icanon", "-echo", "-isig")
	c.Stdin = os.Stdin
	if e = c.Run(); e != nil {
		return e
	}
	defer func() {
		c := exec.Command("stty", strings.TrimSpace(string(b)))
		c.Stdin = os.Stdin
		_ = c.Run()
		fmt.Print("\x1b[?25h\x1b[0m\n")
	}()
	fmt.Print("\x1b[?25l")
	keys := make(chan byte, 1)
	go func() {
		r := bufio.NewReader(os.Stdin)
		for {
			a, e := r.ReadByte()
			if e != nil {
				close(keys)
				return
			}
			keys <- a
		}
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	selected := 0
	for {
		ids := k.ids()
		if selected >= len(ids) {
			selected = len(ids) - 1
		}
		if selected < 0 {
			selected = 0
		}
		fmt.Print("\x1b[H\x1b[2JLOCAL ORCHESTRATOR  |  j/k select · q quit\n\n")
		for n, id := range ids {
			t, e := k.task(id)
			if e != nil {
				continue
			}
			p, _ := os.ReadFile(k.path(id, ".phase"))
			prefix := " "
			if n == selected {
				prefix = ">"
			}
			fmt.Printf("%s %-16s %-17s %-8s %-12s %-13s gates:%d %s\n", prefix, id, k.visibleState(id), clean(string(p)), t.Track, k.profileLabel(id, t), len(k.outstandingGates(id)), clean(t.Title))
		}
		if len(ids) == 0 {
			fmt.Println("No tasks.")
		} else {
			id := ids[selected]
			t, _ := k.task(id)
			fmt.Printf("\n%s  %s\nbase: %s\nprofile: %s\n", id, clean(t.Track), t.Base, k.profileLabel(id, t))
			for _, phase := range phases {
				m, timeout, _, err := k.phasePreset(t, id, phase)
				active, _ := os.ReadFile(k.path(id, ".phase"))
				badge := phaseBadge(k.state(id), string(active), phase, "")
				if err != nil {
					fmt.Printf("  %-8s awaiting profile selection", strings.ToUpper(phase))
				} else {
					fmt.Printf("  %-8s %s / %s / %ds", strings.ToUpper(phase), clean(m.Model), clean(m.Effort), timeout)
				}
				if badge != "" {
					fmt.Printf("  < %s >", badge)
				}
				for n := 0; n < maximumRounds; n++ {
					var r Report
					if readJSON(filepath.Join(k.hist(id), fmt.Sprintf("%s-%d.json", phase, n)), &r) == nil {
						fmt.Printf("  [%d:%s]", n+1, clean(r.Status))
					}
				}
				fmt.Println()
			}
			var r Result
			if readJSON(filepath.Join(k.hist(id), "status.json"), &r) == nil && k.state(id) == "PAUSED" {
				fmt.Printf("\nBLOCKED: %s\n", clean(r.Summary))
				if len(r.History) > 0 {
					fmt.Println(clean(r.History[len(r.History)-1].Report.Summary))
				}
			}
			if exists(filepath.Join(k.hist(id), "rework-approval.json")) {
				fmt.Println("Operator authorized round 3 (final bounded round).")
			}
			if result, ok := k.currentResult(id); ok && result.Status == "approved" {
				fmt.Println("LOCAL REVIEW ONLY — no release approval.")
			}
			for _, gate := range k.outstandingGates(id) {
				fmt.Println("UNVERIFIED RELEASE GATE:", clean(gate))
			}
			fmt.Printf("\n%s\n", clean(t.Description))
		}
		select {
		case a, ok := <-keys:
			if !ok || a == 'q' || a == 3 {
				return nil
			}
			if a == 'j' {
				selected++
			}
			if a == 'k' {
				selected--
			}
		case <-ticker.C:
		}
	}
}
