package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/orchestrate"
)

// runRecord runs `neptuno record args...` in root, with each run saving
// the traces saves names, and returns the runs and what it printed.
func runRecord(t *testing.T, root string, saves map[string][]string, status int, args ...string) ([]orchestrate.RecordRun, string, error) {
	t.Helper()
	var runs []orchestrate.RecordRun
	runRecorded = func(o *orchestrate.Orchestrator, run orchestrate.RecordRun) (int, error) {
		runs = append(runs, run)
		for _, name := range saves[run.Repo] {
			path := o.Project.Path(orchestrate.TracesFolder(run.Repo), name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return 0, err
			}
			if err := os.WriteFile(path, []byte(strings.Join(run.Command, " ")), 0o644); err != nil {
				return 0, err
			}
		}
		return status, nil
	}
	t.Chdir(root)
	cmd := newRecordCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return runs, out.String(), err
}

func TestRecord(t *testing.T) {
	root := execProject(t)
	saved := runRecorded
	t.Cleanup(func() { runRecorded = saved })

	runs, out, err := runRecord(t, root, map[string][]string{"web": {"A.zip", "B.zip"}}, 0,
		"saved-cards", "--about", "Paying with a saved card", "web", "--", "bin/rails", "test", "test/system/a_test.rb")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(runs) != 1 || runs[0].Repo != "web" || strings.Join(runs[0].Command, " ") != "bin/rails test test/system/a_test.rb" {
		t.Errorf("ran %+v", runs)
	}
	if !strings.Contains(out, "Kept 2 traces in tests/recordings/saved-cards/web") {
		t.Errorf("output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "tests/recordings/saved-cards/web/B.zip")); err != nil {
		t.Error(err)
	}

	// A failing shared run keeps its traces and exits non-zero.
	_, out, err = runRecord(t, root, map[string][]string{orchestrate.SharedTraces: {"x-chromium/trace.zip"}}, 1,
		"saved-cards", "shared", "--", "npx playwright test --trace on")
	var status exitStatus
	if !errors.As(err, &status) || status != 1 {
		t.Errorf("err = %v, want exit status 1\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "tests/recordings/saved-cards/_shared/x-chromium/trace.zip")); err != nil {
		t.Error(err)
	}

	// With no command, every run is recorded again.
	runs, out, err = runRecord(t, root, map[string][]string{"web": {"A.zip"}}, 0, "saved-cards")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(runs) != 2 || runs[0].Repo != "web" || runs[1].Repo != orchestrate.SharedTraces {
		t.Errorf("recorded again %+v", runs)
	}
	b, _ := os.ReadFile(filepath.Join(root, "tests/recordings/saved-cards/recording.json"))
	if !strings.Contains(string(b), `"about": "Paying with a saved card"`) {
		t.Errorf("recording.json lost --about:\n%s", b)
	}
	if !strings.Contains(out, "saved no traces") {
		t.Errorf("a run that saved no traces doesn't say so:\n%s", out)
	}
}

func TestRecordRefusesBadArguments(t *testing.T) {
	root := execProject(t)
	saved := runRecorded
	t.Cleanup(func() { runRecorded = saved })
	for _, args := range [][]string{
		{"../x", "web", "--", "true"},
		{"new"},
		{"new", "nope", "--", "true"},
		{"new", "web"},
	} {
		if runs, out, err := runRecord(t, root, nil, 0, args...); err == nil || len(runs) > 0 {
			t.Errorf("record %q ran %v\n%s", args, runs, out)
		}
	}
}
