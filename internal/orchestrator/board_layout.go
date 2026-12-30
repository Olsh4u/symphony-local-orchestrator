package orchestrator

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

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
	return "start " + timeLabel(s.Started) + " / " + max(time.Duration(0), end.Sub(s.Started)).Round(time.Second).String()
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
func sessionGroup(t boardTask) int {
	switch t.State {
	case "WORKTREE":
		return 0
	case "READY":
		return 1
	case "PAUSED":
		return 2
	default:
		return 3
	}
}

var groupNames = []string{"ACTIVE", "QUEUED", "PAUSED", "COMPLETED"}

func orderedSessions(tasks []boardTask) []boardTask {
	sort.SliceStable(tasks, func(i, j int) bool {
		a, b := sessionGroup(tasks[i]), sessionGroup(tasks[j])
		if a != b {
			return a < b
		}
		return tasks[i].ID > tasks[j].ID
	})
	return tasks
}
func wrapTitle(s string, width, limit int) []string {
	words := strings.Fields(safeGate(s))
	if len(words) == 0 {
		return []string{"Untitled task"}
	}
	lines := []string{}
	line := ""
	for i, word := range words {
		next := word
		if line != "" {
			next = line + " " + word
		}
		if displayWidth(next) > width {
			if line == "" {
				lines = append(lines, clip(word, width))
				line = ""
			} else {
				lines = append(lines, line)
				line = clip(word, width)
			}
			if len(lines) >= limit {
				if i < len(words)-1 || line != "" {
					lines[limit-1] = clip(lines[limit-1]+" ...", width)
				}
				return lines[:limit]
			}
		} else {
			line = next
		}
	}
	if line != "" && len(lines) < limit {
		lines = append(lines, line)
	}
	return lines
}
func shortState(state string) string {
	switch state {
	case "WORKTREE":
		return "In progress"
	case "READY":
		return "Queued"
	case "PAUSED":
		return "Paused"
	case "LOCAL REVIEW":
		return "Local review"
	case "CHANGES REQUIRED":
		return "Changes required"
	case "PLAN READY":
		return "Plan ready"
	default:
		return state
	}
}
func sessionRows(tasks []boardTask, selected, width, height int) []string {
	if height <= 0 {
		return nil
	}
	rows := []string{fmt.Sprintf("SESSIONS  %d/%d", selected+1, len(tasks)), ""}
	group, lastGroup := -1, -1
	selectedStart, selectedEnd := 0, 0
	for i, t := range tasks {
		group = sessionGroup(t)
		if group != lastGroup {
			if lastGroup != -1 {
				rows = append(rows, "")
			}
			rows = append(rows, groupNames[group])
			lastGroup = group
		}
		prefix := "  "
		if i == selected {
			prefix = "> "
			selectedStart = len(rows)
		}
		titles := wrapTitle(taskTitle(t.Task), max(1, width-2), 2)
		for n, title := range titles {
			if n == 0 {
				rows = append(rows, prefix+title)
			} else {
				rows = append(rows, "  "+title)
			}
		}
		rows = append(rows, "  "+shortState(t.State)+" | "+t.Profile)
		if i == selected {
			selectedEnd = len(rows)
		}
	}
	if len(rows) <= height {
		return rows
	}
	// Keep the selected card visible and retain a compact sticky list header.
	if height == 1 {
		return []string{clip(rows[selectedStart], width)}
	}
	room := height - 1
	start := 2
	if selectedEnd-start > room {
		start = selectedEnd - room
	}
	start = max(2, min(start, selectedStart))
	end := min(len(rows), start+room)
	return append([]string{fmt.Sprintf("SESSIONS  %d/%d", selected+1, len(tasks))}, rows[start:end]...)
}

type observedEvent struct {
	when  time.Time
	label string
}

func timeline(d boardDetail) []string {
	events := []observedEvent{}
	for _, s := range d.Stages {
		if !s.Finished.IsZero() {
			elapsed := max(time.Duration(0), s.Finished.Sub(s.Started)).Round(time.Second)
			events = append(events, observedEvent{s.Finished, stageName(s.Phase, s.Round) + " — " + s.Status + " (" + elapsed.String() + ")"})
		} else if s.Status == "ACTIVE" && !s.Started.IsZero() {
			events = append(events, observedEvent{s.Started, stageName(s.Phase, s.Round) + " started"})
		} else if s.Status != "PENDING" && !s.LastActivity.IsZero() {
			events = append(events, observedEvent{s.LastActivity, stageName(s.Phase, s.Round) + " — " + s.Status})
		}
	}
	if !d.LastActivity.IsZero() {
		latest := time.Time{}
		for _, e := range events {
			if e.when.After(latest) {
				latest = e.when
			}
		}
		if d.LastActivity.After(latest) {
			events = append(events, observedEvent{d.LastActivity, d.Event})
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].when.Before(events[j].when) })
	if len(events) == 0 {
		return []string{"No observed stage events yet."}
	}
	lines := []string{}
	for _, e := range events {
		lines = append(lines, e.when.Local().Format("15:04:05")+"   "+e.label)
	}
	return lines
}
func sessionHeader(d boardDetail, now time.Time, width int) []string {
	t := d.Task
	lines := []string{"SESSION  " + t.ID}
	lines = append(lines, wrapTitle(taskTitle(t.Task), width, 3)...)
	lines = append(lines, shortState(t.State)+"  |  "+clean(t.Task.Track)+"  |  "+t.Profile)
	for _, s := range d.Stages {
		if s.Status == "ACTIVE" && !s.Started.IsZero() {
			lines = append(lines, "ACTIVE ROLE  "+stageName(s.Phase, s.Round)+"  |  "+max(time.Duration(0), now.Sub(s.Started)).Round(time.Second).String()+" elapsed")
			return lines
		}
	}
	if !d.LastActivity.IsZero() {
		lines = append(lines, "Last observed  "+timeLabel(d.LastActivity))
	}
	return lines
}
func sessionOutcome(d boardDetail) string {
	switch d.Task.State {
	case "READY":
		return "Waiting for the local worker."
	case "WORKTREE":
		return "Working within the frozen task scope."
	case "PAUSED":
		if d.BlockedReason != "" {
			return d.BlockedReason
		}
		return "Waiting for operator action."
	case "LOCAL REVIEW":
		return "Ready for human local review; release not authorized."
	case "CHANGES REQUIRED":
		return "Local review requested changes; inspect current findings."
	case "PLAN READY":
		return "Read-only plan complete; awaiting execution."
	default:
		return "Inspect task detail for current outcome."
	}
}
func sessionBody(d boardDetail) []string {
	lines := []string{"OUTCOME", sessionOutcome(d)}
	if n := len(d.Task.Gates); n > 0 {
		lines = append(lines, fmt.Sprintf("%d unverified release gate(s) — d for details.", n))
	}
	lines = append(lines, "", "SESSION ACTIVITY")
	return append(lines, timeline(d)...)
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
func technicalBody(d boardDetail, now time.Time, width int) []string {
	lines := []string{"DETAILS  |  ROLE GRAPH"}
	if d.Manual {
		lines = append(lines, "Round 3: operator-authorized final rework.")
	}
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
	if d.BlockedReason != "" {
		lines = append(lines, "Blocked: "+d.BlockedReason)
	}
	if len(d.Task.Gates) > 0 {
		lines = append(lines, "", "UNVERIFIED RELEASE GATES")
		for _, gate := range d.Task.Gates {
			lines = append(lines, "- "+safeGate(gate))
		}
	}
	return lines
}
func sessionPane(d boardDetail, now time.Time, width, height, offset int, details bool) ([]string, int) {
	header := sessionHeader(d, now, width)
	body := sessionBody(d)
	if details {
		body = technicalBody(d, now, width)
	}
	if len(header) >= height {
		return header[:max(0, height)], 0
	}
	header = append(header, "")
	room := max(0, height-len(header))
	if len(body) > room && room > 1 {
		room--
	}
	offset = max(0, min(offset, max(0, len(body)-room)))
	lines := append(header, body[offset:min(len(body), offset+room)]...)
	if len(body) > room && len(lines) < height {
		lines = append(lines, fmt.Sprintf("Content %d-%d/%d  h/l scroll", offset+1, offset+room, len(body)))
	}
	return lines, offset
}
func padLine(line string, width int) string {
	line = clip(line, width)
	return line + strings.Repeat(" ", max(0, width-displayWidth(line)))
}
func renderBoard(tasks []boardTask, selected, offset, rows, cols int, d boardDetail, now time.Time, details, sessions bool, filter boardFilter, total int) (string, int) {
	rows, cols = max(1, rows), max(1, cols)
	header := "ORCHESTRA / SESSIONS   / search  f filter  |  j/k or arrows: select  |  Tab/d: details  |  h/l: scroll  |  q: quit"
	if cols < 96 {
		header = "ORCHESTRA  / search  f filter  j/k select  d info  s list  q"
		if sessions {
			header = "ORCHESTRA  / search  f filter  j/k select  Enter/s open  q"
		}
	}
	if filter.Editing {
		header = "SEARCH  type to filter | Enter apply | Esc cancel | Ctrl-U clear"
	}
	lines := []string{header}
	if rows > 1 {
		lines = append(lines, filter.summary(len(tasks), total, cols))
	}
	if len(tasks) == 0 {
		if rows > 2 {
			if total > 0 {
				lines = append(lines, "No matching sessions. Change search or status filter.")
			} else {
				lines = append(lines, "No sessions.")
			}
		}
	} else {
		selected = max(0, min(selected, len(tasks)-1))
		height := max(0, rows-3)
		if cols >= 96 && rows >= 12 {
			leftWidth := min(40, max(28, cols/3))
			rightWidth := cols - leftWidth - 3
			left := sessionRows(tasks, selected, leftWidth, height)
			right, off := sessionPane(d, now, rightWidth, height, offset, details)
			offset = off
			for i := 0; i < height; i++ {
				l, r := "", ""
				if i < len(left) {
					l = left[i]
				}
				if i < len(right) {
					r = right[i]
				}
				lines = append(lines, padLine(l, leftWidth)+" | "+clip(r, rightWidth))
			}
		} else if sessions {
			lines = append(lines, sessionRows(tasks, selected, cols, height)...)
		} else {
			pane, off := sessionPane(d, now, cols, height, offset, details)
			offset = off
			lines = append(lines, pane...)
		}
		if len(lines) < rows {
			footer := fmt.Sprintf("Session %d/%d  |  %s  |  Tab/d: toggle details", selected+1, len(tasks), map[bool]string{true: "Details", false: "Overview"}[details])
			if cols < 96 {
				footer = fmt.Sprintf("Session %d/%d  |  h/l scroll  |  s list", selected+1, len(tasks))
				if sessions {
					footer = fmt.Sprintf("Session %d/%d  |  j/k select  |  Enter/s open", selected+1, len(tasks))
				}
			}
			for len(lines) < rows-1 {
				lines = append(lines, "")
			}
			lines = append(lines, footer)
		}
	}
	for i, line := range lines {
		lines[i] = clip(line, cols)
	}
	return strings.Join(lines[:min(rows, len(lines))], "\n"), offset
}
