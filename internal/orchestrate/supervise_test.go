package orchestrate

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robertoplancarte/neptuno/internal/procfile"
	"github.com/robertoplancarte/neptuno/internal/project"
)

func TestParsePanes(t *testing.T) {
	out := "%1|~|web|~|4242|~|0|~||~||~||~|exec neptuno container-exec api web x\n" +
		"%2|~|worker|~|0|~|1|~|1796648505|~|3|~|1|~|exec neptuno container-exec api worker y\n" +
		"%3|~|css|~|4250|~|0|~||~||~||~|" + DeadPaneCommand("api", "css", "1") + "\n" +
		"%4|~||~|4300|~|0|~||~||~||~|/bin/zsh\n"
	got := parsePanes(out)
	want := []pane{
		{ID: "%1", Process: Process{"web", 4242, ProcRunning}},
		{ID: "%2", Process: Process{"worker", 0, ProcDead}, deadSince: time.Unix(1796648505, 0), deadStatus: "3", held: true},
		{ID: "%3", Process: Process{"css", 0, ProcExited}},
	}
	for i := range got {
		got[i].command = ""
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("parsePanes = %v, want %v", got, want)
	}
}

// TestTmuxSupervisor runs processes in a real tmux server: each in a pane
// of the repo's window with the run in its environment, a process that
// exits leaves a shell through the pane-died hook, restart runs a process
// again with a new pid, and stop closes the window.
func TestTmuxSupervisor(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	if testing.Short() {
		t.Skip("builds neptuno and runs tmux")
	}
	tmp := t.TempDir()
	// tmux's socket goes under TMUX_TMPDIR, and a socket path can be at
	// most 104 bytes on macOS, which t.TempDir() under /var/folders exceeds.
	sockDir, err := os.MkdirTemp("/tmp", "nt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", sockDir)
	// Inside a Rex terminal, neptuno would drive Rex instead of tmux.
	t.Setenv("REX_BLOCK", "")
	t.Setenv("REX_SESSION", "")
	t.Cleanup(func() { _ = exec.Command("tmux", "kill-server").Run() })
	oldPoll := pollInterval
	pollInterval = 50 * time.Millisecond
	t.Cleanup(func() { pollInterval = oldPoll })

	// neptuno runs the pane-died hook; the dashboard only has to stay up.
	bin := filepath.Join(tmp, "neptuno-bin")
	build := exec.Command("go", "build", "-o", bin, "github.com/robertoplancarte/neptuno/cmd/neptuno")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	wrapper := filepath.Join(tmp, "neptuno")
	script := "#!/bin/sh\n[ \"$1\" = dashboard ] && exec sleep 600\nexec " + bin + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(tmp, "proj")
	if err := os.MkdirAll(filepath.Join(root, "repos/api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "compose.yml"), []byte("name: tmuxtest\nservices:\n  api: {build: .}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := project.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{Project: p, Runner: noClaude{ExecRunner{Out: io.Discard, Err: io.Discard}}, Log: io.Discard, Neptuno: wrapper}
	sup := o.supervisor()

	runFile := filepath.Join(tmp, "run-env")
	entries := []procfile.Entry{
		{Name: "web", Command: "echo \"$NEPTUNO_RUN\" > " + runFile + "; exec sleep 600"},
		{Name: "job", Command: "echo boom; exit 3"},
	}
	if err := sup.Start("api", "r1", entries); err != nil {
		t.Fatal(err)
	}

	waitFor := func(what string, ok func(map[string]Process) bool) map[string]Process {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			list, _ := sup.Processes("api")
			m := map[string]Process{}
			for _, p := range list {
				m[p.Name] = p
			}
			if ok(m) {
				return m
			}
			if time.Now().After(deadline) {
				out, _ := exec.Command("tmux", "list-panes", "-a", "-F", "#{window_name} #{@neptuno_proc} #{pane_dead} #{pane_start_command}").CombinedOutput()
				hooks, _ := exec.Command("tmux", "show-hooks", "-w", "-t", o.target("api")).CombinedOutput()
				t.Fatalf("%s: processes %+v\npanes:\n%s\nhooks:\n%s", what, m, out, hooks)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	m := waitFor("web runs and job leaves a shell", func(m map[string]Process) bool {
		return m["web"].Status == ProcRunning && m["web"].PID > 0 && m["job"].Status == ProcExited
	})
	webPID := m["web"].PID
	if b, err := os.ReadFile(runFile); err != nil || strings.TrimSpace(string(b)) != "r1" {
		t.Errorf("NEPTUNO_RUN in web = %q (%v), want r1", b, err)
	}

	if err := sup.Restart("api", "r1", entries[:1]); err != nil {
		t.Fatal(err)
	}
	waitFor("web runs again with a new pid", func(m map[string]Process) bool {
		return m["web"].Status == ProcRunning && m["web"].PID > 0 && m["web"].PID != webPID && m["job"].Status == ProcExited
	})

	// A process whose pane was closed gets a new one.
	panes, _ := tmuxSupervisor{o}.panes("api")
	for _, p := range panes {
		if p.Name == "job" {
			if err := exec.Command("tmux", "kill-pane", "-t", p.ID).Run(); err != nil {
				t.Fatal(err)
			}
		}
	}
	waitFor("job's pane is gone", func(m map[string]Process) bool { _, ok := m["job"]; return !ok })
	if err := sup.Restart("api", "r1", entries[1:]); err != nil {
		t.Fatal(err)
	}
	waitFor("job is back and exits to a shell", func(m map[string]Process) bool { return m["job"].Status == ProcExited })

	if err := sup.Stop("api"); err != nil {
		t.Fatal(err)
	}
	if _, ok := sup.Processes("api"); ok || o.hasWindow("api") {
		t.Error("stop left the repo's window")
	}
}

// noClaude is a runner on a machine without Claude Code, so the dashboard
// window gets no pane for it.
type noClaude struct{ ExecRunner }

func (r noClaude) LookPath(name string) error {
	if name == "claude" {
		return exec.ErrNotFound
	}
	return r.ExecRunner.LookPath(name)
}

func TestProcMark(t *testing.T) {
	repo, proc, ok := ParseProcMark(procMark("api", "web") + "exec neptuno container-exec api web x")
	if !ok || repo != "api" || proc != "web" {
		t.Errorf("ParseProcMark = %q, %q, %v", repo, proc, ok)
	}
	if _, _, ok := ParseProcMark("bin/rails server"); ok {
		t.Error("found a mark in a plain command")
	}
	if got := parsePanes("%5|~||~|42|~|0|~||~||~||~|" + procMark("api", "job") + "sleep 1\n"); len(got) != 1 || got[0].Name != "job" {
		t.Errorf("a pane named only by its command: %v", got)
	}
}
