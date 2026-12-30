package orchestrator

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
}

// Use a conservative terminal width for non-ASCII characters. This avoids
// wrapping even on narrow terminals without importing a Unicode-width library.
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		if r < 128 {
			n++
		} else {
			n += 2
		}
	}
	return n
}
func clip(s string, width int) string {
	s = clean(s)
	if width <= 0 {
		return ""
	}
	if displayWidth(s) <= width {
		return s
	}
	suffix := "..."
	if width < 3 {
		return suffix[:width]
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		n := 1
		if r >= 128 {
			n = 2
		}
		if used+n > width-3 {
			break
		}
		b.WriteRune(r)
		used += n
	}
	return b.String() + suffix
}
func terminalSize() (int, int) {
	c := exec.Command("stty", "size")
	c.Stdin = os.Stdin
	b, e := c.Output()
	if e != nil {
		return 24, 80
	}
	fields := strings.Fields(string(b))
	if len(fields) != 2 {
		return 24, 80
	}
	rows, e1 := strconv.Atoi(fields[0])
	cols, e2 := strconv.Atoi(fields[1])
	if e1 != nil || e2 != nil || rows <= 0 || cols <= 0 {
		return 24, 80
	}
	return rows, cols
}
func boardRow(t boardTask) string {
	return fmt.Sprintf("%s  %s  %s  %s  gates:%d  %s", t.ID, t.State, t.Task.Track, t.Profile, len(t.Gates), safeGate(t.Task.Title))
}
func compactBoardRow(t boardTask, width int) string {
	if width >= 76 {
		return boardRow(t)
	}
	state := t.State
	switch state {
	case "LOCAL REVIEW":
		state = "LOCAL"
	case "CHANGES REQUIRED":
		state = "CHANGES"
	case "REVIEW:UNKNOWN":
		state = "UNKNOWN"
	}
	return fmt.Sprintf("%s %s | %s", t.ID, state, safeGate(t.Task.Title))
}
func timeLabel(t time.Time) string {
	if t.IsZero() {
		return "--:--:--"
	}
	return t.Local().Format("01-02 15:04:05")
}
func stageTime(s boardStage, now time.Time) string {
	if s.Started.IsZero() {
		return "start/duration unavailable"
	}
	end := s.Finished
	if end.IsZero() && s.Status == "ACTIVE" {
		end = now
	}
	if end.IsZero() {
		return "start " + timeLabel(s.Started) + "; end unknown"
	}
	elapsed := max(time.Duration(0), end.Sub(s.Started)).Round(time.Second)
	return "start " + timeLabel(s.Started) + " / " + elapsed.String()
}
func graphLines(stages []boardStage, width int) []string {
	var lines []string
	line := ""
	for _, s := range stages {
		item := stageName(s.Phase, s.Round) + " [" + s.Status + "]"
		if line == "" {
			line = item
			continue
		}
		if displayWidth(line+" -> "+item) > width {
			lines = append(lines, line)
			line = "-> " + item
		} else {
			line += " -> " + item
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}
func safeGate(gate string) string {
	lower := strings.ToLower(gate)
	for _, marker := range []string{"password", "passwd", "authorization", "bearer", "api_key", "api key", "access_token", "secret", "ghp_", "sk-", "/users/", "/home/", "/private/", "http://", "https://"} {
		if strings.Contains(lower, marker) {
			return "[Sensitive details hidden; use show for the complete gate.]"
		}
	}
	return clean(gate)
}
func detailLines(d boardDetail, now time.Time, width int) []string {
	t := d.Task
	lines := []string{
		t.ID + " | " + t.State + " | " + t.Task.Track,
		"Title: " + safeGate(t.Task.Title),
		"Profile: " + t.Profile + " | gates: " + strconv.Itoa(len(t.Gates)) + " unverified",
		"Last: " + timeLabel(d.LastActivity) + " | " + d.Event,
	}
	if d.BlockedReason != "" {
		lines = append(lines, "Blocked: "+d.BlockedReason)
	}
	if t.State == "LOCAL REVIEW" {
		lines = append(lines, "Local approval only; no release approval.")
	}
	if d.Manual {
		lines = append(lines, "Round 3: operator-authorized final rework.")
	}
	lines = append(lines, "ROLES")
	lines = append(lines, graphLines(d.Stages, width)...)
	for _, s := range d.Stages {
		lines = append(lines, stageName(s.Phase, s.Round)+" "+s.Status+" | "+stageTime(s, now))
		if !s.Finished.IsZero() {
			lines = append(lines, "  finished "+timeLabel(s.Finished))
		}
		if s.Model.Model != "" {
			lines = append(lines, fmt.Sprintf("  %s / %s / max %ds", clean(s.Model.Model), clean(s.Model.Effort), s.Timeout))
		}
	}
	if len(t.Gates) > 0 {
		lines = append(lines, "UNVERIFIED RELEASE GATES")
		for _, gate := range t.Gates {
			lines = append(lines, "- "+safeGate(gate))
		}
	}
	return lines
}

// Render a fixed-height viewport. Select remains visible as the queue grows;
// detail scrolling is separate from task navigation.
func renderBoard(tasks []boardTask, selected, offset, rows, cols int, detail boardDetail, now time.Time) (string, int) {
	rows, cols = max(1, rows), max(1, cols)
	header := "LOCAL ORCHESTRATOR  |  j/k or arrows: tasks  |  h/l: details  |  q: quit"
	if cols < 75 {
		header = "LOCAL  j/k: tasks  h/l: info  q: quit"
	}
	lines := []string{header}
	if len(tasks) == 0 {
		if rows > 1 {
			lines = append(lines, "No tasks.")
		}
	} else {
		selected = max(0, min(selected, len(tasks)-1))
		listRows := min(len(tasks), max(1, min(5, rows/4)))
		first := max(0, selected-listRows+1)
		first = min(first, len(tasks)-listRows)
		if rows > 2 {
			lines = append(lines, fmt.Sprintf("TASKS %d/%d", selected+1, len(tasks)))
		}
		for i := first; i < first+listRows && len(lines) < rows; i++ {
			prefix := "  "
			if selected == i {
				prefix = "> "
			}
			lines = append(lines, prefix+compactBoardRow(tasks[i], cols))
		}
		details := detailLines(detail, now, cols)
		if rows > len(lines)+2 {
			lines = append(lines, "")
		}
		room := max(0, rows-len(lines))
		// Reserve a footer when there are more detail rows than will fit.
		if len(details) > room && room > 1 {
			room--
		}
		maxOffset := max(0, len(details)-room)
		offset = max(0, min(offset, maxOffset))
		lines = append(lines, details[offset:min(len(details), offset+room)]...)
		if len(details) > room && len(lines) < rows {
			lines = append(lines, fmt.Sprintf("Details %d-%d/%d  h/l scroll", offset+1, offset+room, len(details)))
		}
	}
	for i, line := range lines {
		lines[i] = clip(line, cols)
	}
	return strings.Join(lines[:min(rows, len(lines))], "\n"), offset
}

type boardKeys struct{ escape int }

func (k *boardKeys) action(b byte) byte {
	if k.escape == 1 {
		k.escape = 0
		if b == '[' {
			k.escape = 2
		}
		return 0
	}
	if k.escape == 2 {
		k.escape = 0
		switch b {
		case 'A':
			return 'k'
		case 'B':
			return 'j'
		case 'C':
			return 'l'
		case 'D':
			return 'h'
		}
		return 0
	}
	if b == 27 {
		k.escape = 1
		return 0
	}
	return b
}
func colorBoard(screen string) string {
	if _, disabled := os.LookupEnv("NO_COLOR"); disabled {
		return screen
	}
	// Only fixed status words; the plain renderer has already stripped controls.
	return strings.NewReplacer(
		"[ACTIVE]", "[\x1b[36mACTIVE\x1b[0m]",
		"[LOCAL OK]", "[\x1b[32mLOCAL OK\x1b[0m]",
		"[BLOCKED]", "[\x1b[31mBLOCKED\x1b[0m]",
		"[PAUSED]", "[\x1b[33mPAUSED\x1b[0m]",
		"[CHANGES]", "[\x1b[33mCHANGES\x1b[0m]",
		"[ERROR]", "[\x1b[31mERROR\x1b[0m]",
	).Replace(screen)
}
func (k Kit) board(interactive bool) error {
	list := func() error {
		for _, t := range k.boardTasks() {
			fmt.Println(boardRow(t))
		}
		return nil
	}
	if !interactive {
		return list()
	}
	in, e := os.Stdin.Stat()
	out, oe := os.Stdout.Stat()
	if e != nil || oe != nil || in.Mode()&os.ModeCharDevice == 0 || out.Mode()&os.ModeCharDevice == 0 {
		return list()
	}
	// No TUI dependency: preserve and restore the terminal's existing settings.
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
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupt)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	selected, offset := 0, 0
	selectedID := ""
	var decoder boardKeys
	for {
		tasks := k.boardTasks()
		var detail boardDetail
		if len(tasks) > 0 {
			selected = max(0, min(selected, len(tasks)-1))
			for i, t := range tasks {
				if t.ID == selectedID {
					selected = i
					break
				}
			}
			if selectedID != tasks[selected].ID {
				offset = 0
				selectedID = tasks[selected].ID
			}
			detail = k.boardDetail(tasks[selected])
		}
		rows, cols := terminalSize()
		var screen string
		screen, offset = renderBoard(tasks, selected, offset, rows, cols, detail, time.Now())
		fmt.Print("\x1b[H\x1b[2J", colorBoard(screen))
		select {
		case <-interrupt:
			return nil
		case a, ok := <-keys:
			if !ok {
				return nil
			}
			action := decoder.action(a)
			switch action {
			case 'q', 3:
				return nil
			case 'j', 'k', 'g', 'G':
				if len(tasks) == 0 {
					continue
				}
				if action == 'g' {
					selected = 0
				} else if action == 'G' {
					selected = len(tasks) - 1
				} else if action == 'j' {
					selected++
				} else {
					selected--
				}
				selected = max(0, min(selected, len(tasks)-1))
				selectedID = tasks[selected].ID
				offset = 0
			case 'h', '[':
				offset--
			case 'l', ']':
				offset++
			}
		case <-ticker.C:
		}
	}
}
