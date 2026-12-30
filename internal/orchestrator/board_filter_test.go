package orchestrator

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func filterFixture() []boardTask {
	return []boardTask{
		{ID: "LAB-000000000001", Task: Task{Title: "Обновить каталог", Track: "shop"}, State: "WORKTREE", Phase: "EXECUTE"},
		{ID: "LAB-000000000002", Task: Task{Title: "Review catalog", Track: "shop"}, State: "WORKTREE", Phase: "REVIEW"},
		{ID: "LAB-000000000003", Task: Task{Title: "Completed task", Track: "demo"}, State: "LOCAL REVIEW"},
		{ID: "LAB-000000000004", Task: Task{Title: "Waiting", Track: "demo"}, State: "PAUSED"},
		{ID: "LAB-000000000005", Task: Task{Description: "Legacy title\nsecret second line", Track: "demo"}, State: "READY"},
		{ID: "LAB-000000000006", Task: Task{Title: "Plan-only sample", Track: "demo"}, State: "PLAN READY"},
	}
}
func TestSessionFiltersAndStableSelection(t *testing.T) {
	all := orderedSessions(filterFixture())
	want := map[string]int{"All": 6, "Active": 2, "Review": 2, "Done": 1, "Paused": 1}
	var filter boardFilter
	for range statusFilters {
		visible := filter.apply(all)
		if len(visible) != want[statusFilters[filter.status]] {
			t.Fatal(statusFilters[filter.status], visible)
		}
		filter.cycle()
	}
	if filter.status != 0 {
		t.Fatal("cycle did not return to All")
	}
	for query, count := range map[string]int{"КАТАЛОГ": 1, "SHOP": 2, "lab-000000000003": 1, "legacy TITLE": 1, "secret second line": 0} {
		filter.Query = query
		if got := filter.apply(all); len(got) != count {
			t.Fatal(query, got)
		}
	}
	preferred := "LAB-000000000003"
	filter.Query = "shop"
	visible := filter.apply(all)
	if selectedIndex(visible, preferred) != 0 {
		t.Fatal("missing anchor should select first match")
	}
	filter.Query = ""
	visible = filter.apply(all)
	if visible[selectedIndex(visible, preferred)].ID != preferred {
		t.Fatal("ID not restored after filter clear")
	}
	// Refresh/reordering does not change the chosen session.
	all[0], all[len(all)-1] = all[len(all)-1], all[0]
	if all[selectedIndex(all, preferred)].ID != preferred {
		t.Fatal("selection followed position, not ID")
	}
}
func TestSearchEditingUnicodeAndNoMatches(t *testing.T) {
	f := boardFilter{Query: "old"}
	f.start()
	f.edit(21)
	for _, r := range "Каталог" {
		f.edit(r)
	}
	f.edit(127)
	if f.Query != "Катало" {
		t.Fatal(f.Query)
	}
	f.edit('г')
	f.edit('\n')
	if f.Editing || f.Query != "Каталог" {
		t.Fatal(f)
	}
	f.start()
	f.edit('x')
	f.edit(27)
	if f.Editing || f.Query != "Каталог" {
		t.Fatal("Esc failed to restore query", f)
	}
	f.start()
	f.edit(21)
	for range 130 {
		f.edit('я')
	}
	if utf8.RuneCountInString(f.Query) != 120 {
		t.Fatal("query not bounded")
	}
	if !strings.Contains(f.summary(0, 6, 45), "...") {
		t.Fatal("edited tail not shown")
	}
	screen, _ := renderBoard(nil, 0, 0, 18, 72, boardDetail{}, time.Now(), false, false, f, 6)
	if !strings.Contains(screen, "0/6 sessions") || !strings.Contains(screen, "No matching sessions") || !strings.Contains(screen, "SEARCH") {
		t.Fatal(screen)
	}
}
func TestExplicitTaskTitleAndLegacyFallback(t *testing.T) {
	base, profile, title, e := parseSubmission([]string{"main", "--title", "Fix card contract", "--profile=quick"})
	if e != nil || base != "main" || profile != "quick" || title != "Fix card contract" {
		t.Fatal(base, profile, title, e)
	}
	for _, a := range [][]string{{"--title"}, {"--title="}, {"--title", "one\ntwo"}, {"--title", strings.Repeat("x", 121)}, {"--title=x", "--title=y"}} {
		if _, _, _, e = parseSubmission(a); e == nil {
			t.Fatal("invalid title accepted", a)
		}
	}
	k, _ := reviewFixture(t)
	description := "Full technical scope, not a session label.\nPreserve behavior."
	id, e := k.enqueue("demo", description, "HEAD", "plan", "quick", "Fix card contract")
	if e != nil {
		t.Fatal(e)
	}
	stored, e := k.task(id)
	if e != nil || stored.Title != "Fix card contract" || stored.Description != description {
		t.Fatal(stored, e)
	}
	if got := taskTitle(Task{Description: "Legacy first line\nfull text"}); got != "Legacy first line" {
		t.Fatal(got)
	}
	if got := taskTitle(Task{Title: strings.Repeat("я", 200)}); utf8.RuneCountInString(got) > 120 {
		t.Fatal("old title overflow", got)
	}
}
func TestBoardFramesSkipUnchangedAndEraseTrailingRows(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	if got := boardFrame("same", "same", 18, 72, 18, 72); got != "" {
		t.Fatal("unchanged frame repainted")
	}
	if got := boardFrame("long previous", "short", 18, 72, 18, 72); !strings.HasPrefix(got, "\x1b[H") || strings.Contains(got, "\x1b[2J") || !strings.Contains(got, "short\x1b[K") || !strings.Contains(got, "\x1b[2;1H\x1b[J") {
		t.Fatal("incorrect partial redraw", got)
	}
	if got := boardFrame("same", "same", 18, 72, 35, 140); got == "" {
		t.Fatal("resize not repainted")
	}
}
