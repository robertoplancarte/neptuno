package tui

import (
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/orchestrate"
)

func searchRows() []orchestrate.ServiceStatus {
	return []orchestrate.ServiceStatus{
		{Name: "web", Repo: true},
		{Name: "redis"},
		{Name: "Api", Repo: true},
		{Name: "postgres"},
		{Name: "admin-api", Repo: true},
		{Name: "billing", Repo: true},
	}
}

func newSearchDashboard() *dashboard {
	m := newDashboard(DashboardOptions{Project: "acme", Status: searchRows})
	m.Update(statusMsg(searchRows()))
	m.Update(volumesMsg{list: []orchestrate.Volume{{Name: "pgdata"}, {Name: "cache"}, {Name: "Assets"}}})
	return m
}

func names(m *dashboard) []string {
	var out []string
	for i := 0; i < m.total(); i++ {
		out = append(out, m.itemName(i))
	}
	return out
}

func TestListsSortAlphabetically(t *testing.T) {
	m := newSearchDashboard()
	want := "admin-api Api billing web postgres redis Assets cache pgdata"
	if got := strings.Join(names(m), " "); got != want {
		t.Fatalf("order = %q, want %q", got, want)
	}
}

func TestSearchJumpsAsYouType(t *testing.T) {
	m := newSearchDashboard()
	key(m, "/", "b")
	if m.cursor != 2 {
		t.Fatalf("after /b cursor = %d (%s), want billing", m.cursor, m.itemName(m.cursor))
	}
	key(m, "x")
	if m.cursor != 0 {
		t.Fatalf("no match should go back to where the search began, cursor = %d", m.cursor)
	}
	if !strings.Contains(m.View(), "no match") && !strings.Contains(m.searchPrompt(), "no match") {
		t.Fatalf("prompt should say no match: %q", m.searchPrompt())
	}
	key(m, "esc")
	if m.search != nil || m.cursor != 0 {
		t.Fatalf("esc should cancel the search: %+v cursor %d", m.search, m.cursor)
	}
}

func TestSearchNextAndPrevious(t *testing.T) {
	m := newSearchDashboard()
	key(m, "/", "a", "p", "i", "enter")
	if m.cursor != 0 || !m.searchActive() {
		t.Fatalf("/api should land on admin-api, cursor = %d", m.cursor)
	}
	key(m, "n")
	if m.itemName(m.cursor) != "Api" {
		t.Fatalf("n should go to Api (smartcase), got %s", m.itemName(m.cursor))
	}
	key(m, "n")
	if m.itemName(m.cursor) != "admin-api" || !strings.Contains(m.message, "BOTTOM") {
		t.Fatalf("n should wrap to admin-api, got %s, message %q", m.itemName(m.cursor), m.message)
	}
	key(m, "N")
	if m.itemName(m.cursor) != "Api" {
		t.Fatalf("N should wrap back to Api, got %s", m.itemName(m.cursor))
	}
	if m.form != nil {
		t.Fatal("n must not open the add-repo form while a search is on")
	}
	key(m, "esc")
	if m.search != nil {
		t.Fatal("esc should end the search")
	}
	key(m, "n")
	if m.form == nil {
		t.Fatal("n should add a repo again once the search ended")
	}
}

func TestSearchSmartcase(t *testing.T) {
	m := newSearchDashboard()
	key(m, "/", "A", "enter")
	if m.itemName(m.cursor) != "Api" {
		t.Fatalf("/A should match only Api, got %s", m.itemName(m.cursor))
	}
}

func TestSearchStaysInFocusedList(t *testing.T) {
	m := newSearchDashboard()
	key(m, "tab", "tab")
	if m.focusSection() != sectionVolumes {
		t.Fatalf("focus = %d, want volumes", m.focusSection())
	}
	key(m, "/", "a")
	if m.itemName(m.cursor) != "Assets" {
		t.Fatalf("/a in Volumes should find Assets, got %s", m.itemName(m.cursor))
	}
	key(m, "enter", "tab")
	if m.search != nil {
		t.Fatal("leaving the list should drop its search")
	}
}

func TestSearchNotFoundOnEnter(t *testing.T) {
	m := newSearchDashboard()
	key(m, "/", "z", "z", "enter")
	if m.search != nil || !strings.Contains(m.message, "pattern not found") {
		t.Fatalf("search = %+v, message %q", m.search, m.message)
	}
}

func TestSearchBackspaceAndRepeat(t *testing.T) {
	m := newSearchDashboard()
	key(m, "/", "w", "e", "x")
	key(m, "backspace")
	if m.search.query != "we" || m.itemName(m.cursor) != "web" {
		t.Fatalf("backspace: query %q on %s", m.search.query, m.itemName(m.cursor))
	}
	key(m, "enter", "k")
	key(m, "/", "enter")
	if m.itemName(m.cursor) != "web" || !m.searchActive() {
		t.Fatalf("an empty search should repeat /we, on %s", m.itemName(m.cursor))
	}
}
