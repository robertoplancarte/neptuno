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
	shared := orchestrate.SharedTraces

	runs, out, err := runRecord(t, root, map[string][]string{shared: {"pays/trace.zip", "fails/trace.zip"}}, 0,
		"saved-cards", "--about", "Paying with a saved card", "checkout.spec.ts:12", "cards.spec.ts")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(runs) != 1 || runs[0].Repo != shared || strings.Join(runs[0].Command, " ") != "npx playwright test checkout.spec.ts:12 cards.spec.ts" {
		t.Errorf("ran %+v", runs)
	}
	if !strings.Contains(out, "Kept 2 traces in tests/recordings/saved-cards") {
		t.Errorf("output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "tests/recordings/saved-cards/_shared/fails/trace.zip")); err != nil {
		t.Error(err)
	}

	// Recording other tests replaces them; a failure keeps its traces and
	// exits non-zero.
	_, out, err = runRecord(t, root, map[string][]string{shared: {"wallet/trace.zip"}}, 1, "saved-cards", "wallet.spec.ts")
	var status exitStatus
	if !errors.As(err, &status) || status != 1 {
		t.Errorf("err = %v, want exit status 1\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "tests/recordings/saved-cards/_shared/fails/trace.zip")); !os.IsNotExist(err) {
		t.Errorf("the earlier tests' traces stayed: %v", err)
	}

	// With no tests, the same ones are recorded again.
	runs, out, err = runRecord(t, root, nil, 0, "saved-cards")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(runs) != 1 || strings.Join(runs[0].Command, " ") != "npx playwright test wallet.spec.ts" {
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
		{"../x", "a.spec.ts"},
		{"new"},
	} {
		if runs, out, err := runRecord(t, root, nil, 0, args...); err == nil || len(runs) > 0 {
			t.Errorf("record %q ran %v\n%s", args, runs, out)
		}
	}
}

func TestRetest(t *testing.T) {
	root := execProject(t)
	saved := runRecorded
	t.Cleanup(func() { runRecorded = saved })
	var runs []orchestrate.RecordRun
	runRecorded = func(o *orchestrate.Orchestrator, run orchestrate.RecordRun) (int, error) {
		runs = append(runs, run)
		dir := o.Project.Path(orchestrate.TracesFolder(run.Repo), "pays")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return 0, err
		}
		os.WriteFile(filepath.Join(dir, "trace.json"), []byte(`{"test": "a.spec.ts › pays", "result": "failed", "location": "a.spec.ts:3", "finished_at": "2026-12-09T10:00:00Z"}`), 0o644)
		return 1, os.WriteFile(filepath.Join(dir, "trace.zip"), []byte("zip"), 0o644)
	}
	t.Chdir(root)
	cmd := newRetestCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"tests", "a.spec.ts:3"})
	err := cmd.Execute()
	var status exitStatus
	if !errors.As(err, &status) {
		t.Fatalf("err = %v\n%s", err, out.String())
	}
	if len(runs) != 1 || runs[0].Repo != orchestrate.SharedTraces || strings.Join(runs[0].Command, " ") != "npx playwright test a.spec.ts:3" {
		t.Errorf("ran %+v", runs)
	}
	runDirs, _ := filepath.Glob(filepath.Join(root, "tests/history/_shared/a.spec.ts_pays/20261209T100000Z*/trace.zip"))
	if len(runDirs) != 1 {
		t.Errorf("history has %q\n%s", runDirs, out.String())
	}
}
