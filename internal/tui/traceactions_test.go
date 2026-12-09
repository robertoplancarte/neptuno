package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
)

func TestTraceActionsRunTestsAgain(t *testing.T) {
	m, _, _ := newRecordingsDashboard(t, true)
	m.opts.Neptuno, m.opts.Root = "echo", t.TempDir()
	m.height = 60

	// The recording's folder records it again.
	key(m, "tab", "tab", "down")
	m.tab = tabActions
	view := ansi.Strip(m.View())
	for _, want := range []string{"Actions for saved-cards/", "Record saved-cards again", "Delete the recording saved-cards"} {
		if !strings.Contains(view, want) {
			t.Errorf("recording actions missing %q:\n%s", want, view)
		}
	}
	m.tab = tabInfo
	drain(t, m, key(m, "r"))
	a := m.actions[testsAction("recordings/saved-cards")]
	if a == nil || !reflect.DeepEqual(a.lines, []string{"record saved-cards"}) || m.actions["api"] != a {
		t.Fatalf("r on a recording ran %+v", a)
	}
	if view := ansi.Strip(m.View()); !strings.Contains(view, "record saved-cards ── done") {
		t.Errorf("the panel doesn't show the run:\n%s", view)
	}

	// A repo's failed trace runs its test again.
	for range 4 {
		key(m, "down")
	}
	if tr, ok := m.currentTrace(); !ok || tr.Recording != "" || !tr.Failed() {
		t.Fatalf("cursor on %+v", tr)
	}
	drain(t, m, key(m, "r"))
	a = m.actions[testsAction("api")]
	if a == nil || !reflect.DeepEqual(a.lines, []string{"exec api -- env PLAYWRIGHT_TRACE=all bin/rails test test/system/checkout_test.rb:12"}) {
		t.Fatalf("r on a trace ran %+v", a)
	}

	// api's folder runs its failed tests; one without a location can't.
	key(m, "up")
	if r := m.folderRerun(traceItem{folder: "api"}); !reflect.DeepEqual(r.args, []string{"exec", "api", "--", "env", "PLAYWRIGHT_TRACE=all", "bin/rails", "test", "test/system/checkout_test.rb:12"}) {
		t.Errorf("api's folder re-runs %q", r.args)
	}
	if r := m.traceRerun(orchestrate.Trace{Repo: "api", Test: "x"}); r.note == "" {
		t.Error("a trace with no location can be run again")
	}
	if r := m.traceRerun(orchestrate.Trace{Repo: orchestrate.SharedTraces, Test: "x", Location: "a.spec.ts:1"}); r.note == "" {
		t.Error("a shared trace can be run again")
	}
}

func TestTraceActionsDelete(t *testing.T) {
	root := t.TempDir()
	file := func(rel string) string {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	zip := file("repos/api/tmp/playwright-traces/CheckoutTest_test_paying_by_card.zip")
	json := file("repos/api/tmp/playwright-traces/CheckoutTest_test_paying_by_card.json")
	rec := file("tests/recordings/saved-cards/recording.json")

	m, _, _ := newRecordingsDashboard(t, true)
	m.opts.Root = root
	for i := range m.traces {
		if m.traces[i].Recording == "" && m.traces[i].File == "CheckoutTest_test_paying_by_card.zip" {
			m.traces[i].Path = zip
		}
	}

	// Any key but y cancels.
	key(m, "tab", "tab", "down", "down", "down", "down", "down")
	if tr, ok := m.currentTrace(); !ok || tr.Path != zip {
		t.Fatalf("cursor on %+v", tr)
	}
	key(m, "d")
	if view := ansi.Strip(m.View()); !strings.Contains(view, "Delete CheckoutTest#paying_by_card's trace?") {
		t.Errorf("d doesn't ask:\n%s", view)
	}
	key(m, "x")
	if _, err := os.Stat(zip); err != nil || m.message != "nothing deleted" {
		t.Fatalf("x deleted it, or says %q", m.message)
	}
	key(m, "d", "y")
	for _, p := range []string{zip, json} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there", p)
		}
	}

	// A recording goes whole.
	key(m, "up", "up", "up", "up")
	if it, ok := m.currentTraceFolder(); !ok || it.folder != "recordings/saved-cards" {
		t.Fatalf("cursor on %+v", it)
	}
	key(m, "d", "y")
	if _, err := os.Stat(filepath.Dir(rec)); !os.IsNotExist(err) {
		t.Errorf("the recording is still there: %v, message %q", err, m.message)
	}
}
