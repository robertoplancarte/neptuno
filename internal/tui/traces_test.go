package tui

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/robertoplancarte/neptuno/internal/proxy"
)

// recordingTraces are two recordings' traces, and a repo's failed system
// test's trace, which the dashboard doesn't list.
func recordingTraces() ([]orchestrate.Trace, error) {
	return []orchestrate.Trace{
		{Repo: "api", Test: "LoginTest#test_signing_in", Result: "failed", File: "LoginTest_test_signing_in.zip",
			Finished: time.Date(2026, 10, 30, 13, 59, 0, 0, time.Local)},
		{Recording: "checkout", Repo: orchestrate.SharedTraces, Test: "cart.spec.ts › adds", Result: "passed", File: "cart-adds/trace.zip",
			Location: "cart.spec.ts:3", Finished: time.Date(2026, 10, 30, 12, 0, 0, 0, time.Local)},
		{Recording: "saved-cards", Repo: "api", Test: "CardsTest#test_saving", Result: "passed", File: "CardsTest_test_saving.zip",
			Finished: time.Date(2026, 10, 30, 13, 0, 0, 0, time.Local)},
		{Recording: "saved-cards", Repo: "api", Test: "CheckoutTest#test_paying_by_card", Result: "failed", Location: "test/system/checkout_test.rb:12",
			Failure: `expected to find text "Paid" in "Card declined"`, File: "CheckoutTest_test_paying_by_card.zip",
			Finished: time.Date(2026, 10, 30, 13, 55, 0, 0, time.Local), Duration: 2300 * time.Millisecond, Size: 48 << 10,
			Tags: []string{"@predeploy"}},
	}, nil
}

func testRecordings() ([]orchestrate.Recording, error) {
	return []orchestrate.Recording{
		{Name: "checkout", Runs: []orchestrate.RecordRun{{Repo: orchestrate.SharedTraces, Command: []string{"npx", "playwright", "test", "cart.spec.ts"}, Traces: 1}}},
		// Its run kept no traces, but it still shows.
		{Name: "empty", Runs: []orchestrate.RecordRun{{Repo: orchestrate.SharedTraces, Command: []string{"npx", "playwright", "test", "x.spec.ts"}}}},
		{Name: "saved-cards", About: "Paying with a saved card", Runs: []orchestrate.RecordRun{
			{Repo: "api", Command: []string{"bin/rails", "test", "test/system/cards_test.rb"}, Status: 1, Traces: 2,
				RecordedAt: time.Date(2026, 10, 30, 13, 1, 0, 0, time.Local)},
		}},
	}, nil
}

// playwrightRows are dashboardRows with the playwright service.
func playwrightRows(playwright string) func() []orchestrate.ServiceStatus {
	return func() []orchestrate.ServiceStatus {
		return append(dashboardRows(), orchestrate.ServiceStatus{Name: "playwright", Container: playwright})
	}
}

func newPlaywrightDashboard(t *testing.T, playwright string, served bool) (*dashboard, *[]string, *[]string) {
	var opened, copied []string
	m := newTestDashboard()
	m.opts.Status, m.opts.Traces, m.opts.Recordings = playwrightRows(playwright), recordingTraces, testRecordings
	m.opts.RecordingsServed = func() bool { return served }
	m.opts.OpenURL = func(u string) error { opened = append(opened, u); return nil }
	m.opts.Copy = func(s string) error { copied = append(copied, s); return nil }
	m.width, m.height = 140, 50
	m.Update(statusMsg(m.opts.Status()))
	m.Update(m.loadTraces()())
	return m, &opened, &copied
}

func newRecordingsDashboard(t *testing.T, served bool) (*dashboard, *[]string, *[]string) {
	return newPlaywrightDashboard(t, "running", served)
}

// recordingRows are the Project Integration Tests list's rows, folders by name and their
// traces indented.
func recordingRows(m *dashboard) []string {
	var rows []string
	for _, it := range m.traceItems() {
		if it.trace == nil {
			rows = append(rows, folderName(it.folder))
		} else {
			rows = append(rows, "  "+it.trace.Test)
		}
	}
	return rows
}

func TestDashboardHasNoRecordingsWithoutPlaywright(t *testing.T) {
	m := newTestDashboard()
	m.opts.Traces = func() ([]orchestrate.Trace, error) { return nil, nil }
	m.width, m.height = 140, 40
	m.Update(m.loadTraces()())
	if view := m.View(); strings.Contains(view, "Project Integration Tests") {
		t.Errorf("a project without Playwright shows recordings:\n%s", view)
	}
	if m.total() != len(m.rows) || m.sections() != 3 {
		t.Errorf("the cursor reaches %d rows in %d lists", m.total(), m.sections())
	}
}

func TestDashboardListsRecordings(t *testing.T) {
	m, opened, copied := newRecordingsDashboard(t, true)
	want := []string{"checkout", "  cart.spec.ts › adds", "empty", "saved-cards", "  CardsTest#test_saving", "  CheckoutTest#test_paying_by_card"}
	if rows := recordingRows(m); strings.Join(rows, "|") != strings.Join(want, "|") {
		t.Fatalf("rows = %q, want %q", rows, want)
	}
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "Project Integration Tests 3") || strings.Contains(view, "LoginTest") || strings.Contains(view, "Traces") {
		t.Errorf("the list isn't just the recordings:\n%s", view)
	}

	// tab cycles repos, services, volumes (none here) and recordings.
	key(m, "tab", "tab", "down", "down")
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "recordings/empty" {
		t.Fatalf("cursor on %+v", it)
	}
	key(m, "down")
	view = ansi.Strip(m.View())
	for _, want := range []string{"saved-cards", "Paying with a saved card", "recording, 2 traces, 1 failed",
		"tests/recordings/saved-cards", "bin/rails test test/system/cards_test.rb", "✗ exit 1", "neptuno record saved-cards"} {
		if !strings.Contains(view, want) {
			t.Errorf("recording panel missing %q:\n%s", want, view)
		}
	}
	key(m, "y")
	if len(*copied) != 1 || (*copied)[0] != "neptuno record saved-cards" {
		t.Errorf("y copied %q", *copied)
	}

	key(m, "down", "down")
	tr, ok := m.currentTrace()
	if !ok || tr.Recording != "saved-cards" || tr.Result != "failed" {
		t.Fatalf("cursor on %+v", tr)
	}
	view = ansi.Strip(m.View())
	for _, want := range []string{"Recording  saved-cards", "Card declined", "test/system/checkout_test.rb:12", "ran 2.3s", "48 KB",
		"tests/recordings/saved-cards/api/CheckoutTest_test_paying_by_card.zip", "@predeploy (runs before deployments)", "enter open in Trace Viewer"} {
		if !strings.Contains(view, want) {
			t.Errorf("trace panel missing %q:\n%s", want, view)
		}
	}
	if cmd := key(m, "u"); cmd != nil || !strings.Contains(m.message, "enter replays a trace") {
		t.Errorf("u on a trace ran %v, message %q", cmd, m.message)
	}
	if cmd := key(m, "enter"); cmd != nil {
		cmd()
	}
	if len(*opened) != 1 || !strings.Contains((*opened)[0], url.QueryEscape("http://playwright.localhost/traces/_recordings/saved-cards/api/CheckoutTest_test_paying_by_card.zip")) {
		t.Errorf("opened %q", *opened)
	}

	key(m, "tab", "tab")
	if r, ok := m.current(); !ok || r.Name != "api" {
		t.Errorf("tab from the recordings did not go back to the repos: cursor %d", m.cursor)
	}
}

func TestCompactDashboardListsRecordings(t *testing.T) {
	m, _, _ := newRecordingsDashboard(t, true)
	m.width, m.height = 60, 10
	key(m, "tab", "tab", "down")
	view := ansi.Strip(m.View())
	for _, want := range []string{"PROJECT INTEGRATION TESTS", "▾ checkout/", "> ", "cart.spec.ts › adds", "enter open in Trace Viewer"} {
		if !strings.Contains(view, want) {
			t.Errorf("compact view missing %q:\n%s", want, view)
		}
	}
}

func TestDashboardKeepsCursorOnTraceWhenListChanges(t *testing.T) {
	m, _, _ := newRecordingsDashboard(t, true)
	key(m, "tab", "tab", "down", "down", "down", "down")
	if tr, _ := m.currentTrace(); tr.Test != "CardsTest#test_saving" {
		t.Fatalf("cursor on %q", tr.Test)
	}
	// A recording that sorts first appears.
	list, _ := recordingTraces()
	list = append([]orchestrate.Trace{{Recording: "a-first", Repo: "api", Test: "LoginTest#test_signing_in", File: "LoginTest_test_signing_in.zip"}}, list...)
	recs, _ := testRecordings()
	m.Update(tracesMsg{list: list, recs: recs, served: true})
	if tr, _ := m.currentTrace(); tr.Test != "CardsTest#test_saving" {
		t.Errorf("cursor moved to %q", tr.Test)
	}
}

func TestDashboardRecordingsNeedPlaywrightRunning(t *testing.T) {
	m, opened, _ := newPlaywrightDashboard(t, "exited", true)
	key(m, "tab", "tab", "down")
	if cmd := key(m, "enter"); cmd != nil || len(*opened) != 0 || !strings.Contains(m.message, "playwright service is exited") {
		t.Errorf("enter with playwright stopped: %v, opened %v, message %q", cmd, *opened, m.message)
	}
	if view := m.View(); !strings.Contains(view, "start it (u on it in Services)") {
		t.Errorf("trace panel doesn't say playwright is stopped:\n%s", view)
	}
}

func TestDashboardEmptyRecordings(t *testing.T) {
	m, _, _ := newRecordingsDashboard(t, true)
	m.Update(tracesMsg{served: true})
	view := m.View()
	for _, want := range []string{"Project Integration Tests 0", noTraces} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
	// With nothing in it, tab skips the list, on to the Project box and
	// back to the repos.
	key(m, "tab", "tab", "tab")
	if _, ok := m.currentTrace(); ok || m.focusSection() != sectionRepos {
		t.Errorf("tab stopped on the empty Project Integration Tests list: cursor %d", m.cursor)
	}
}

func TestTraceURLFollowsTheProxyPort(t *testing.T) {
	m, opened, _ := newRecordingsDashboard(t, true)
	rows := playwrightRows("running")()
	rows[len(rows)-1].URLs = []proxy.Link{{URL: "http://playwright.localhost:8080"}}
	m.Update(statusMsg(rows))
	key(m, "tab", "tab", "down", "enter")()
	want := "http://playwright.localhost:8080/trace/index.html?trace=" +
		url.QueryEscape("http://playwright.localhost:8080/traces/_recordings/checkout/_shared/cart-adds/trace.zip")
	if len(*opened) != 1 || (*opened)[0] != want {
		t.Errorf("opened %v, want %s", *opened, want)
	}
}

func TestDashboardFoldsRecordings(t *testing.T) {
	m, _, _ := newRecordingsDashboard(t, true)
	key(m, "tab", "tab")
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "recordings/checkout" {
		t.Fatalf("cursor on %+v", it)
	}
	// enter closes a folder, and the cursor stays on it.
	key(m, "enter")
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "recordings/checkout" || !m.collapsed["recordings/checkout"] {
		t.Fatalf("enter on checkout's folder: cursor %d, collapsed %v", m.cursor, m.collapsed)
	}
	if view := ansi.Strip(m.View()); !strings.Contains(view, "▸ checkout/  recording, 1 trace") || strings.Contains(view, "cart.spec.ts › adds") {
		t.Errorf("closed folder still shows its traces:\n%s", view)
	}
	key(m, "down")
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "recordings/empty" {
		t.Fatalf("down from a closed folder did not reach the next one: cursor %d", m.cursor)
	}
	// Search finds folders by their names.
	key(m, "/", "s", "a", "v", "enter")
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "recordings/saved-cards" {
		t.Errorf("/sav did not reach saved-cards: cursor %d", m.cursor)
	}
}

func TestDashboardSaysAnOldTraceViewerCantOpenRecordings(t *testing.T) {
	m, opened, _ := newRecordingsDashboard(t, false)
	key(m, "tab", "tab", "down")
	if tr, ok := m.currentTrace(); !ok || tr.Recording == "" {
		t.Fatalf("cursor on %+v", tr)
	}
	if cmd := key(m, "enter"); cmd != nil || len(*opened) > 0 || !strings.Contains(m.message, "predates recordings") {
		t.Errorf("enter opened %q, message %q", *opened, m.message)
	}
}
