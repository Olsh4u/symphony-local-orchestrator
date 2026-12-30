package orchestrator

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

var statusFilters = []string{"All", "Active", "Review", "Done", "Paused"}

type boardFilter struct {
	Instance string
	status   int
	Query    string
	Editing  bool
	previous string
}

func (f *boardFilter) cycle() { f.status = (f.status + 1) % len(statusFilters) }
func (f *boardFilter) start() { f.previous = f.Query; f.Editing = true }
func (f *boardFilter) edit(r rune) {
	switch r {
	case 27:
		f.Query = f.previous
		f.Editing = false
	case '\r', '\n':
		f.Editing = false
	case 21:
		f.Query = ""
	case 8, 127:
		_, n := utf8.DecodeLastRuneInString(f.Query)
		if n > 0 {
			f.Query = f.Query[:len(f.Query)-n]
		}
	default:
		if unicode.IsPrint(r) && !unicode.Is(unicode.Cf, r) && utf8.RuneCountInString(f.Query) < 120 {
			f.Query += string(r)
		}
	}
}
func (f boardFilter) matches(t boardTask) bool {
	// Review is a live independent reviewer or a terminal result requiring
	// operator action; Done is completed local review, never a release claim.
	review := t.State == "WORKTREE" && t.Phase == "REVIEW" || t.State == "CHANGES REQUIRED" || t.State == "PLAN READY"
	switch statusFilters[f.status] {
	case "Active":
		if t.State != "READY" && (t.State != "WORKTREE" || review) {
			return false
		}
	case "Review":
		if !review {
			return false
		}
	case "Done":
		if t.State != "LOCAL REVIEW" {
			return false
		}
	case "Paused":
		if t.State != "PAUSED" {
			return false
		}
	}
	query := strings.ToLower(strings.TrimSpace(f.Query))
	if query == "" {
		return true
	}
	return strings.Contains(strings.ToLower(taskTitle(t.Task)), query) || strings.Contains(strings.ToLower(t.Task.Track), query) || strings.Contains(strings.ToLower(t.ID), query)
}
func (f boardFilter) apply(tasks []boardTask) []boardTask {
	visible := make([]boardTask, 0, len(tasks))
	for _, task := range tasks {
		if f.matches(task) {
			visible = append(visible, task)
		}
	}
	return visible
}
func (f boardFilter) summary(visible, total, width int) string {
	s := fmt.Sprintf("Filter: %s  |  %d/%d sessions", statusFilters[f.status], visible, total)
	if f.Instance != "" {
		s = "@" + f.Instance + "  |  " + s
	}
	query := clean(f.Query)
	if query == "" && !f.Editing {
		return s
	}
	prefix := s + "  |  Search: "
	suffix := ""
	if f.Editing {
		suffix = "_"
	}
	// Keep the end being edited visible in a narrow terminal.
	room := width - displayWidth(prefix) - len(suffix)
	if room < 8 {
		prefix = fmt.Sprintf("%s %d/%d /", statusFilters[f.status], visible, total)
		if f.Instance != "" {
			prefix = "@" + f.Instance + " " + prefix
		}
		room = width - displayWidth(prefix) - len(suffix)
	}
	if displayWidth(query) > room && room > 3 {
		runes := []rune(query)
		start := len(runes)
		used := 0
		for start > 0 && used+cellWidth(runes[start-1]) <= room-3 {
			start--
			used += cellWidth(runes[start])
		}
		query = "..." + string(runes[start:])
	}
	return prefix + query + suffix
}
func selectedIndex(tasks []boardTask, preferred string) int {
	for i, t := range tasks {
		if t.ID == preferred {
			return i
		}
	}
	return 0
}
