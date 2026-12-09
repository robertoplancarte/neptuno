package orchestrate

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRecordingName(t *testing.T) {
	for _, ok := range []string{"saved-cards", "Checkout_2", "v1.2"} {
		if err := ValidateRecordingName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "_shared", ".hidden", "a/b", "a..b", "with space"} {
		if ValidateRecordingName(bad) == nil {
			t.Errorf("%q is accepted", bad)
		}
	}
}

func TestRecordCollectsTheRunsTraces(t *testing.T) {
	o := tracesProject(t)
	before := o.SnapshotTraces("shop")
	dir := o.Project.Path(TracesFolder("shop"))
	// The run saves a new trace and replaces one; CartTest's stays as it was.
	write(t, filepath.Join(dir, "CardsTest_test_saving.zip"), "new")
	write(t, filepath.Join(dir, "CardsTest_test_saving.json"), `{"test": "CardsTest#test_saving", "result": "passed", "finished_at": "2026-12-09T10:00:01Z"}`)
	write(t, filepath.Join(dir, "CheckoutTest_test_paying.zip"), "zip again")
	write(t, filepath.Join(dir, "CheckoutTest_test_paying.json"), `{"test": "CheckoutTest#test_paying", "result": "passed", "finished_at": "2026-12-09T10:00:00Z"}`)
	// A trace an earlier run left in the recording goes.
	write(t, o.Project.Path(RecordingFolder("saved-cards"), "shop", "Stale.zip"), "old")

	traces, err := o.NewTraces("shop", before)
	n := len(traces)
	if err != nil || n != 2 {
		t.Fatalf("NewTraces = %d, %v; want 2", n, err)
	}
	if err := o.CollectTraces("saved-cards", "shop", traces); err != nil {
		t.Fatal(err)
	}
	rec := Recording{Name: "saved-cards", About: "Paying with a saved card"}
	rec.SetRun(RecordRun{Repo: "shop", Command: []string{"bin/rails", "test"}, Traces: 1})
	rec.SetRun(RecordRun{Repo: SharedTraces, Command: []string{"npx", "playwright", "test"}})
	rec.SetRun(RecordRun{Repo: "shop", Command: []string{"bin/rails", "test", "test/system"}, Traces: n})
	if err := o.SaveRecording(rec); err != nil {
		t.Fatal(err)
	}

	got, ok, err := o.LoadRecording("saved-cards")
	if err != nil || !ok {
		t.Fatalf("LoadRecording: %v, %v", ok, err)
	}
	if got.About != rec.About || len(got.Runs) != 2 || got.Runs[0].Traces != 2 || strings.Join(got.Runs[0].Command, " ") != "bin/rails test test/system" {
		t.Errorf("recording = %+v", got)
	}
	ignore, _ := os.ReadFile(o.Project.Path(RecordingsDir, ".gitignore"))
	if !strings.Contains(string(ignore), "*/*/") {
		t.Errorf(".gitignore = %q", ignore)
	}

	list, err := o.Traces()
	if err != nil {
		t.Fatal(err)
	}
	var recorded []string
	for _, tr := range list {
		if tr.Recording != "" {
			root, file := tr.ViewerPath()
			recorded = append(recorded, tr.Recording+" "+tr.Repo+" "+tr.Test+" "+root+"/"+file)
		}
	}
	// In the order they ran.
	want := []string{
		"saved-cards shop CheckoutTest#test_paying _recordings/saved-cards/shop/CheckoutTest_test_paying.zip",
		"saved-cards shop CardsTest#test_saving _recordings/saved-cards/shop/CardsTest_test_saving.zip",
	}
	if !reflect.DeepEqual(recorded, want) {
		t.Errorf("recorded traces = %q, want %q", recorded, want)
	}
	if f := list[len(list)-1].Folder(); filepath.ToSlash(f) != "tests/recordings/saved-cards/shop" {
		t.Errorf("Folder = %s", f)
	}
}

func TestRecordingsServed(t *testing.T) {
	o := tracesProject(t)
	if !o.RecordingsServed() {
		t.Error("a compose.yml without the trace server can't be told to update it")
	}
	write(t, o.Project.Path("compose.yml"), "services:\n  playwright:\n    command: file = path.join(dir, \"tmp\", \"playwright-traces\")\n")
	if o.RecordingsServed() {
		t.Error("an old trace server serves recordings")
	}
	write(t, o.Project.Path("compose.yml"), "services:\n  playwright:\n    command: playwright-traces _recordings _history\n")
	if !o.RecordingsServed() {
		t.Error("the new trace server doesn't serve recordings")
	}
}
