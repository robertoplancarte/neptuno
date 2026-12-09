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

func testTraces() ([]orchestrate.Trace, error) {
	return []orchestrate.Trace{
		{Repo: "api", Test: "CheckoutTest#test_paying_by_card", Result: "failed", Location: "test/system/checkout_test.rb:12",
			Failure: `expected to find text "Paid" in "Card declined"`, File: "CheckoutTest_test_paying_by_card.zip",
			Finished: time.Date(2026, 10, 30, 13, 55, 0, 0, time.Local), Duration: 2300 * time.Millisecond, Size: 48 << 10},
		{Repo: "api", Test: "CartTest#test_adding", Result: "passed", File: "CartTest_test_adding.zip",
			Finished: time.Date(2026, 10, 30, 12, 0, 0, 0, time.Local)},
	}, nil
}

// playwrightRows are dashboardRows with api's container depending on the
// playwright service.
func playwrightRows(playwright string) func() []orchestrate.ServiceStatus {
	return func() []orchestrate.ServiceStatus {
		rows := dashboardRows()
		rows[0].DependsOn = []string{"postgres", "playwright"}
		return append(rows, orchestrate.ServiceStatus{Name: "playwright", Container: playwright})
	}
}

func newTracesDashboard(t *testing.T, playwright string) (*dashboard, *[]string) {
	var opened []string
	m := newTestDashboard()
	m.opts.Status, m.opts.Traces = playwrightRows(playwright), testTraces
	m.opts.OpenURL = func(u string) error { opened = append(opened, u); return nil }
	m.width, m.height = 140, 40
	m.Update(statusMsg(m.opts.Status()))
	m.Update(m.loadTraces()())
	return m, &opened
}

func TestDashboardHasNoTracesWithoutPlaywright(t *testing.T) {
	m := newTestDashboard()
	m.opts.Traces = testTraces
	m.width, m.height = 140, 40
	m.Update(m.loadTraces()())
	if view := m.View(); strings.Contains(view, "Traces") || strings.Contains(view, "CheckoutTest") {
		t.Errorf("a project with no Playwright repo shows traces:\n%s", view)
	}
	if m.total() != len(m.rows) || m.sections() != 3 {
		t.Errorf("the cursor reaches %d rows in %d lists", m.total(), m.sections())
	}
}

func TestDashboardListsTraces(t *testing.T) {
	m, opened := newTracesDashboard(t, "running")
	view := m.View()
	for _, want := range []string{"Traces 2", "CheckoutTest#paying_by_card", "✗ failed", "CartTest#adding", "✓ passed", "5m",
		"Traces     2 saved, 1 failed  (in the Traces list)"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}

	// tab cycles repos, services, volumes (none here) and traces, whose
	// first row is api's folder.
	key(m, "tab", "tab")
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "api" {
		t.Fatalf("tab tab did not reach api's folder: cursor %d", m.cursor)
	}
	key(m, "down")
	tr, ok := m.currentTrace()
	if !ok || tr.Test != "CheckoutTest#test_paying_by_card" {
		t.Fatalf("down did not reach the first trace: cursor %d", m.cursor)
	}
	view = m.View()
	for _, want := range []string{
		"Trace │ Actions", "Card declined", "test/system/checkout_test.rb:12", "ran 2.3s", "48 KB",
		"repos/api/tmp/playwright-traces/CheckoutTest_test_paying_by_card.zip",
		"neptuno exec api -- bin/rails test test/system/checkout_test.rb:12", "PLAYWRIGHT_TRACE=all",
		"enter open in Trace Viewer",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("trace panel missing %q:\n%s", want, view)
		}
	}
	if cmd := key(m, "u"); cmd != nil || !strings.Contains(m.message, "enter replays a trace") {
		t.Errorf("u on a trace ran %v, message %q", cmd, m.message)
	}

	cmd := key(m, "enter")
	if cmd == nil {
		t.Fatalf("enter did nothing: %q", m.message)
	}
	if msg := cmd(); msg != nil {
		t.Errorf("opening sent %v", msg)
	}
	if len(*opened) != 1 {
		t.Fatalf("opened %v", *opened)
	}
	u, err := url.Parse((*opened)[0])
	if err != nil || u.Host != "playwright.localhost" || u.Path != "/trace/index.html" ||
		u.Query().Get("trace") != "http://playwright.localhost/traces/api/CheckoutTest_test_paying_by_card.zip" {
		t.Errorf("opened %q", (*opened)[0])
	}

	key(m, "tab")
	if r, ok := m.current(); !ok || r.Name != "api" {
		t.Errorf("tab from the traces did not go back to the repos: cursor %d", m.cursor)
	}
}

func TestCompactDashboardListsTraces(t *testing.T) {
	m, _ := newTracesDashboard(t, "running")
	m.width, m.height = 60, 10
	key(m, "tab", "tab", "down")
	view := ansi.Strip(m.View())
	for _, want := range []string{"TRACES", "▾ api/", "> ", "CheckoutTest#paying_by_card", "enter open in Trace Viewer"} {
		if !strings.Contains(view, want) {
			t.Errorf("compact view missing %q:\n%s", want, view)
		}
	}
}

func TestDashboardKeepsCursorOnTraceWhenListChanges(t *testing.T) {
	m, _ := newTracesDashboard(t, "running")
	key(m, "tab", "tab", "down", "down")
	if tr, _ := m.currentTrace(); tr.Test != "CartTest#test_adding" {
		t.Fatalf("cursor on %q", tr.Test)
	}
	// A new failure lands at the top of the list.
	list, _ := testTraces()
	list = append([]orchestrate.Trace{{Repo: "api", Test: "LoginTest#test_signing_in", Result: "error", File: "LoginTest_test_signing_in.zip",
		Finished: time.Date(2026, 10, 30, 13, 59, 0, 0, time.Local)}}, list...)
	m.Update(tracesMsg{list: list})
	if tr, _ := m.currentTrace(); tr.Test != "CartTest#test_adding" {
		t.Errorf("cursor moved to %q", tr.Test)
	}
}

func TestDashboardTracesNeedPlaywrightRunning(t *testing.T) {
	m, opened := newTracesDashboard(t, "exited")
	key(m, "tab", "tab", "down")
	if cmd := key(m, "enter"); cmd != nil || len(*opened) != 0 || !strings.Contains(m.message, "playwright service is exited") {
		t.Errorf("enter with playwright stopped: %v, opened %v, message %q", cmd, *opened, m.message)
	}
	if view := m.View(); !strings.Contains(view, "start it (u on it in Services)") {
		t.Errorf("trace panel doesn't say playwright is stopped:\n%s", view)
	}
}

func TestDashboardEmptyTraces(t *testing.T) {
	m, _ := newTracesDashboard(t, "running")
	m.Update(tracesMsg{})
	view := m.View()
	for _, want := range []string{"Traces 0", noTraces, "none yet; a failed system test saves one in tmp/playwright-traces"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
	// With nothing in it, tab skips the list.
	key(m, "tab", "tab")
	if _, ok := m.currentTrace(); ok || m.focusSection() != sectionRepos {
		t.Errorf("tab stopped on the empty Traces list: cursor %d", m.cursor)
	}
}

func TestTraceURLFollowsTheProxyPort(t *testing.T) {
	m, opened := newTracesDashboard(t, "running")
	rows := playwrightRows("running")()
	rows[len(rows)-1].URLs = []proxy.Link{{URL: "http://playwright.localhost:8080"}}
	m.Update(statusMsg(rows))
	key(m, "tab", "tab", "down", "enter")()
	want := "http://playwright.localhost:8080/trace/index.html?trace=" +
		url.QueryEscape("http://playwright.localhost:8080/traces/api/CheckoutTest_test_paying_by_card.zip")
	if len(*opened) != 1 || (*opened)[0] != want {
		t.Errorf("opened %v, want %s", *opened, want)
	}
}

func TestDashboardNestsTracesInFolders(t *testing.T) {
	m, opened := newTracesDashboard(t, "running")
	list, _ := testTraces()
	list = append(list,
		orchestrate.Trace{Repo: orchestrate.SharedTraces, Test: "checkout-across-apps-chromium", File: "checkout-across-apps-chromium/trace.zip",
			Finished: time.Date(2026, 10, 30, 13, 58, 0, 0, time.Local)},
		orchestrate.Trace{Repo: "shop", Test: "SearchTest#test_finding", Result: "error", File: "SearchTest_test_finding.zip",
			Finished: time.Date(2026, 10, 30, 13, 0, 0, 0, time.Local)})
	m.Update(tracesMsg{list: list})

	// Folders by name, shared last, each with its traces newest first.
	var got []string
	for _, it := range m.traceItems() {
		if it.trace == nil {
			got = append(got, folderName(it.folder)+"/")
		} else {
			got = append(got, it.trace.Test)
		}
	}
	want := []string{"api/", "CheckoutTest#test_paying_by_card", "CartTest#test_adding",
		"shop/", "SearchTest#test_finding", "tests/", "checkout-across-apps-chromium"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Traces list = %q, want %q", got, want)
	}
	key(m, "tab", "tab")
	view := ansi.Strip(m.View())
	for _, want := range []string{"Traces 4", "▾ api/  2 traces, 1 failed", "▾ shop/  1 trace, 1 failed", "▾ tests/  1 trace"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}

	for _, want := range []string{"Repo       api", "Folder     repos/api/tmp/playwright-traces", "enter closes the folder"} {
		if !strings.Contains(view, want) {
			t.Errorf("folder panel missing %q:\n%s", want, view)
		}
	}

	// enter closes a folder, and the cursor stays on it.
	key(m, "enter")
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "api" || !m.collapsed["api"] {
		t.Fatalf("enter on api's folder: cursor %d, collapsed %v", m.cursor, m.collapsed)
	}
	if view := ansi.Strip(m.View()); !strings.Contains(view, "▸ api/  2 traces, 1 failed") || strings.Contains(view, "CartTest#adding") {
		t.Errorf("closed folder still shows its traces:\n%s", view)
	}
	key(m, "down")
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "shop" {
		t.Fatalf("down from a closed folder did not reach the next one: cursor %d", m.cursor)
	}
	// A new list keeps folders closed and the cursor on its folder.
	m.Update(tracesMsg{list: list})
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "shop" || !m.collapsed["api"] {
		t.Errorf("reloading moved the cursor to %d or opened api", m.cursor)
	}

	// The shared folder's traces open from tests/tmp/playwright-traces.
	key(m, "down", "down", "down")
	tr, ok := m.currentTrace()
	if !ok || !tr.Shared() {
		t.Fatalf("cursor %d is not on the shared trace", m.cursor)
	}
	view = ansi.Strip(m.View())
	for _, want := range []string{"Folder     tests (integration tests, in tests/)", "tests/tmp/playwright-traces/checkout-across-apps-chromium/trace.zip"} {
		if !strings.Contains(view, want) {
			t.Errorf("shared trace panel missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "neptuno exec _shared") {
		t.Errorf("shared trace panel suggests running it in a repo:\n%s", view)
	}
	key(m, "enter")()
	u, err := url.Parse((*opened)[0])
	if err != nil || u.Query().Get("trace") != "http://playwright.localhost/traces/_shared/checkout-across-apps-chromium/trace.zip" {
		t.Errorf("opened %v", *opened)
	}

	// Search finds folders by their names.
	key(m, "/", "s", "h", "o", "p", "enter")
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "shop" {
		t.Errorf("/shop did not reach shop's folder: cursor %d", m.cursor)
	}
}

func TestDashboardShowsSharedTracesWithoutPlaywrightRepos(t *testing.T) {
	m := newTestDashboard()
	m.opts.Traces = func() ([]orchestrate.Trace, error) {
		return []orchestrate.Trace{{Repo: orchestrate.SharedTraces, Test: "journey", File: "journey.zip", Finished: time.Now()}}, nil
	}
	m.width, m.height = 140, 40
	m.Update(m.loadTraces()())
	if view := ansi.Strip(m.View()); !strings.Contains(view, "▾ tests/  1 trace") {
		t.Errorf("shared traces don't show without a Playwright repo:\n%s", view)
	}
}

func recordingTraces() ([]orchestrate.Trace, error) {
	list, _ := testTraces()
	return append(list,
		orchestrate.Trace{Recording: "saved-cards", Repo: "api", Test: "CardsTest#test_saving", Result: "passed", File: "CardsTest_test_saving.zip",
			Finished: time.Date(2026, 10, 30, 13, 0, 0, 0, time.Local)},
		orchestrate.Trace{Recording: "saved-cards", Repo: "api", Test: "CheckoutTest#test_paying_by_card", Result: "failed", File: "CheckoutTest_test_paying_by_card.zip",
			Finished: time.Date(2026, 10, 30, 13, 1, 0, 0, time.Local)},
	), nil
}

func testRecordings() ([]orchestrate.Recording, error) {
	return []orchestrate.Recording{
		{Name: "saved-cards", About: "Paying with a saved card", Runs: []orchestrate.RecordRun{
			{Repo: "api", Command: []string{"bin/rails", "test", "test/system/cards_test.rb"}, Status: 1, Traces: 2,
				RecordedAt: time.Date(2026, 10, 30, 13, 1, 0, 0, time.Local)},
		}},
		// Its run kept no traces, but it still shows.
		{Name: "empty", Runs: []orchestrate.RecordRun{{Repo: "api", Command: []string{"bin/rails", "test"}}}},
	}, nil
}

func newRecordingsDashboard(t *testing.T, served bool) (*dashboard, *[]string, *[]string) {
	var opened, copied []string
	m := newTestDashboard()
	m.opts.Status, m.opts.Traces, m.opts.Recordings = playwrightRows("running"), recordingTraces, testRecordings
	m.opts.RecordingsServed = func() bool { return served }
	m.opts.OpenURL = func(u string) error { opened = append(opened, u); return nil }
	m.opts.Copy = func(s string) error { copied = append(copied, s); return nil }
	m.width, m.height = 140, 50
	m.Update(statusMsg(m.opts.Status()))
	m.Update(m.loadTraces()())
	return m, &opened, &copied
}

func TestDashboardListsRecordingsFirst(t *testing.T) {
	m, opened, copied := newRecordingsDashboard(t, true)
	var rows []string
	for _, it := range m.traceItems() {
		if it.trace == nil {
			rows = append(rows, folderName(it.folder))
		} else {
			rows = append(rows, "  "+it.trace.Test)
		}
	}
	want := []string{"empty", "saved-cards", "  CardsTest#test_saving", "  CheckoutTest#test_paying_by_card",
		"api", "  CheckoutTest#test_paying_by_card", "  CartTest#test_adding"}
	if strings.Join(rows, "|") != strings.Join(want, "|") {
		t.Fatalf("rows = %q, want %q", rows, want)
	}
	// The repo's own count leaves the recordings out.
	if view := m.View(); !strings.Contains(view, "Traces     2 saved, 1 failed") {
		t.Errorf("api's Info counts the recordings' traces:\n%s", view)
	}

	key(m, "tab", "tab", "down")
	view := ansi.Strip(m.View())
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
	if tr, ok := m.currentTrace(); !ok || tr.Recording != "saved-cards" || tr.Result != "failed" {
		t.Fatalf("cursor on %+v", tr)
	}
	if view := ansi.Strip(m.View()); !strings.Contains(view, "tests/recordings/saved-cards/api/CheckoutTest_test_paying_by_card.zip") {
		t.Errorf("trace panel doesn't show the recording's file:\n%s", view)
	}
	if cmd := key(m, "enter"); cmd != nil {
		cmd()
	}
	if len(*opened) != 1 || !strings.Contains((*opened)[0], url.QueryEscape("/traces/_recordings/saved-cards/api/CheckoutTest_test_paying_by_card.zip")) {
		t.Errorf("opened %q", *opened)
	}
}

func TestDashboardSaysAnOldTraceViewerCantOpenRecordings(t *testing.T) {
	m, opened, _ := newRecordingsDashboard(t, false)
	key(m, "tab", "tab", "down", "down")
	if tr, ok := m.currentTrace(); !ok || tr.Recording == "" {
		t.Fatalf("cursor on %+v", tr)
	}
	if cmd := key(m, "enter"); cmd != nil || len(*opened) > 0 || !strings.Contains(m.message, "predates recordings") {
		t.Errorf("enter opened %q, message %q", *opened, m.message)
	}
}
