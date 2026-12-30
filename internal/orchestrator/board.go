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

// Approximate terminal cell widths for common text and wide CJK/emoji.
// Combining marks occupy no cells; control/format characters were sanitized.
func cellWidth(r rune) int {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
		return 0
	}
	if r >= 0x1100 && (r <= 0x115f || r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) || (r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) || (r >= 0xfe10 && r <= 0xfe6f) ||
		(r >= 0xff01 && r <= 0xff60) || (r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1faff) || (r >= 0x20000 && r <= 0x3fffd)) {
		return 2
	}
	return 1
}
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		n += cellWidth(r)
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
	if width < 3 {
		return strings.Repeat(".", width)
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		n := cellWidth(r)
		if used+n > width-3 {
			break
		}
		b.WriteRune(r)
		used += n
	}
	return b.String() + "..."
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
	return fmt.Sprintf("%s  %s  %s  %s  gates:%d  %s", t.ID, t.State, t.Task.Track, t.Profile, len(t.Gates), safeGate(taskTitle(t.Task)))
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
	if b == '\r' || b == '\n' {
		return 's'
	}
	return b
}
func colorBoard(screen string) string {
	if _, disabled := os.LookupEnv("NO_COLOR"); disabled {
		return screen
	}
	// Highlight only the selected session card, leaving the right pane neutral.
	if strings.HasPrefix(screen, "> ") {
		if i := strings.Index(screen, " | "); i >= 0 {
			return "\x1b[1;36m" + screen[:i] + "\x1b[0m" + colorBoard(screen[i:])
		}
		return "\x1b[1;36m" + screen + "\x1b[0m"
	}
	// Only fixed status words; the plain renderer has already stripped controls.
	return strings.NewReplacer(
		"ORCHESTRA / SESSIONS", "\x1b[1mORCHESTRA / SESSIONS\x1b[0m",
		"ACTIVE ROLE", "\x1b[1;36mACTIVE ROLE\x1b[0m",
		"SESSION ACTIVITY", "\x1b[1mSESSION ACTIVITY\x1b[0m",
		"OUTCOME", "\x1b[1mOUTCOME\x1b[0m",
		"Filter: ", "\x1b[1mFilter: \x1b[0m",
		"  In progress |", "  \x1b[36mIn progress\x1b[0m |",
		"  Paused |", "  \x1b[33mPaused\x1b[0m |",
		"  Local review |", "  \x1b[32mLocal review\x1b[0m |",
		"  Changes required |", "  \x1b[33mChanges required\x1b[0m |",
		"[ACTIVE]", "[\x1b[36mACTIVE\x1b[0m]",
		"[LOCAL OK]", "[\x1b[32mLOCAL OK\x1b[0m]",
		"[BLOCKED]", "[\x1b[31mBLOCKED\x1b[0m]",
		"[PAUSED]", "[\x1b[33mPAUSED\x1b[0m]",
		"[CHANGES]", "[\x1b[33mCHANGES\x1b[0m]",
		"[ERROR]", "[\x1b[31mERROR\x1b[0m]",
	).Replace(screen)
}

// One buffered frame only when content or dimensions change. Cursor positioning
// avoids full-screen clears and erases stale suffixes/unused rows after resize.
func boardFrame(previous, screen string, previousRows, previousCols, rows, cols int) string {
	if previous == screen && previousRows == rows && previousCols == cols {
		return ""
	}
	var b strings.Builder
	b.WriteString("\x1b[H")
	lines := strings.Split(screen, "\n")
	for i, line := range lines {
		if i > 0 {
			fmt.Fprintf(&b, "\x1b[%d;1H", i+1)
		}
		b.WriteString(colorBoard(line))
		if displayWidth(line) < cols {
			b.WriteString("\x1b[K")
		}
	}
	if len(lines) < rows {
		fmt.Fprintf(&b, "\x1b[%d;1H\x1b[J", len(lines)+1)
	}
	return b.String()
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
	keys := make(chan rune, 1)
	go func() {
		r := bufio.NewReader(os.Stdin)
		for {
			a, _, e := r.ReadRune()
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
	selectedID, visibleID := "", ""
	detailMode, sessionList := false, false
	var decoder boardKeys
	filter := boardFilter{Instance: k.Instance}
	previousScreen := ""
	previousRows, previousCols := 0, 0
	for {
		all := orderedSessions(k.boardTasks())
		if selectedID != "" {
			found := false
			for _, t := range all {
				if t.ID == selectedID {
					found = true
					break
				}
			}
			if !found {
				selectedID = ""
			}
		}
		if selectedID == "" && len(all) > 0 {
			selectedID = all[0].ID
		}
		tasks := filter.apply(all)
		var detail boardDetail
		selected = selectedIndex(tasks, selectedID)
		if len(tasks) > 0 {
			if visibleID != tasks[selected].ID {
				offset = 0
				visibleID = tasks[selected].ID
			}
			detail = k.boardDetail(tasks[selected])
		} else {
			visibleID = ""
			offset = 0
		}
		rows, cols := terminalSize()
		screen, off := renderBoard(tasks, selected, offset, rows, cols, detail, time.Now(), detailMode, sessionList, filter, len(all))
		offset = off
		if frame := boardFrame(previousScreen, screen, previousRows, previousCols, rows, cols); frame != "" {
			fmt.Print(frame)
			previousScreen, previousRows, previousCols = screen, rows, cols
		}
		select {
		case <-interrupt:
			return nil
		case a, ok := <-keys:
			if !ok {
				return nil
			}
			if a == 3 {
				return nil
			}
			if filter.Editing {
				filter.edit(a)
				continue
			}
			if a > 127 {
				continue
			}
			action := decoder.action(byte(a))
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
			case '/':
				filter.start()
			case 'f':
				filter.cycle()
				offset = 0
			case 'd', 9:
				detailMode = !detailMode
				sessionList = false
				offset = 0
			case 's':
				if cols < 96 || rows < 12 {
					sessionList = !sessionList
					offset = 0
				}
			case 'h', '[':
				offset--
			case 'l', ']':
				offset++
			}
		case <-ticker.C:
		}
	}
}
