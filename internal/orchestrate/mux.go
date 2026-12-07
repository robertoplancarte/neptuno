package orchestrate

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Multiplexer is the terminal multiplexer that holds the project's
// session: its first window runs the dashboard with Claude Code below it,
// and each repo gets a window with its processes, which the multiplexer's
// Supervisor runs. tmux is the default; Rex is the other.
type Multiplexer interface {
	// Name is the multiplexer's program, such as tmux.
	Name() string
	// Inside reports whether neptuno runs in one of this multiplexer's
	// terminals.
	Inside() bool
	// HasSession reports whether the project's session exists.
	HasSession() bool
	// HasWindow reports whether the session has a window named name.
	HasWindow(name string) bool
	// Windows lists the names of the session's windows.
	Windows() map[string]bool
	// NewDashboardWindow creates the session with a first window named
	// DashboardWindow that runs command, or adds that window, as the first
	// one if the multiplexer can, to the session that exists.
	NewDashboardWindow(command string) error
	// SplitClaude adds a pane running command below the dashboard, taking
	// percent of the window, without moving focus to it.
	SplitClaude(command string, percent int) error
	// ClaudePane names the Claude Code pane of the dashboard window, or is
	// "" when it has none.
	ClaudePane() string
	// Select focuses the window, and the pane in it when pane is not "".
	Select(window, pane string) error
	// KillWindow closes a window and what runs in it.
	KillWindow(name string) error
	// KillSession closes the session and what runs in it.
	KillSession() error
	// Attach shows the session: attaches this terminal to it, switches to
	// it, or says how to open it.
	Attach() error
	// AttachHint tells the user how to open the session, for when neptuno
	// doesn't.
	AttachHint() string
	// Focus shows a window from inside the dashboard. It returns the
	// command to hand the terminal to, when showing it means attaching.
	Focus(window string) (*exec.Cmd, error)
	// Supervisor runs the repos' processes in the session's windows.
	Supervisor() Supervisor
}

// MuxEnv names the variable that chooses the multiplexer: tmux or rex.
const MuxEnv = "NEPTUNO_MUX"

// Mux is the orchestrator's multiplexer: the one it was given, the one
// NEPTUNO_MUX names, the one neptuno runs inside, or the first of tmux and
// Rex that is installed, tmux when neither is.
func (o *Orchestrator) Mux() Multiplexer {
	if o.Multiplexer != nil {
		return o.Multiplexer
	}
	return o.muxNamed(ChooseMux(o.Runner.LookPath))
}

func (o *Orchestrator) muxNamed(name string) Multiplexer {
	if name == "rex" {
		return rexMux{o}
	}
	return tmuxMux{o}
}

// ChooseMux picks the multiplexer by name, as Mux does: NEPTUNO_MUX, then
// the one neptuno runs in, then the first installed.
func ChooseMux(lookPath func(string) error) string {
	switch v := strings.ToLower(os.Getenv(MuxEnv)); v {
	case "tmux", "rex":
		return v
	}
	switch {
	case insideRex():
		return "rex"
	case os.Getenv("TMUX") != "":
		return "tmux"
	case lookPath("tmux") == nil:
		return "tmux"
	case lookPath("rex") == nil:
		return "rex"
	}
	return "tmux"
}

// tmuxMux keeps the project's session in tmux.
type tmuxMux struct{ o *Orchestrator }

func (t tmuxMux) run(args ...string) error {
	return t.o.Runner.Run(t.o.Project.Root, "tmux", args...)
}

func (t tmuxMux) check(args ...string) bool {
	return t.o.Runner.Check(t.o.Project.Root, "tmux", args...)
}

func (t tmuxMux) session() string { return "=" + t.o.SessionName() }

func (tmuxMux) Name() string { return "tmux" }

func (tmuxMux) Inside() bool { return os.Getenv("TMUX") != "" }

func (t tmuxMux) HasSession() bool { return t.check("has-session", "-t", t.session()) }

func (t tmuxMux) HasWindow(name string) bool {
	return t.HasSession() && t.check("list-panes", "-t", t.o.target(name))
}

func (t tmuxMux) Windows() map[string]bool {
	windows := map[string]bool{}
	if !t.HasSession() {
		return windows
	}
	out, _ := t.o.Runner.Output(t.o.Project.Root, "tmux", "list-windows", "-t", t.session(), "-F", "#{window_name}")
	for _, w := range strings.Fields(out) {
		windows[w] = true
	}
	return windows
}

func (t tmuxMux) NewDashboardWindow(command string) error {
	root := t.o.Project.Root
	if !t.HasSession() {
		return t.run("new-session", "-d", "-s", t.o.SessionName(), "-n", DashboardWindow, "-c", root, command)
	}
	return t.run("new-window", "-d", "-b", "-t", t.session()+":^", "-n", DashboardWindow, "-c", root, command)
}

func (t tmuxMux) SplitClaude(command string, percent int) error {
	return t.run("split-window", "-v", "-d", "-l", fmt.Sprintf("%d%%", percent),
		"-t", t.o.target(DashboardWindow), "-c", t.o.Project.Root, command)
}

func (t tmuxMux) ClaudePane() string {
	out, err := t.o.Runner.Output(t.o.Project.Root, "tmux", "list-panes", "-t", t.o.target(DashboardWindow),
		"-F", "#{pane_id}"+paneSep+"#{pane_start_command}")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		id, command, _ := strings.Cut(line, paneSep)
		if strings.Contains(command, strings.TrimSpace(claudeMark)) {
			return id
		}
	}
	return ""
}

func (t tmuxMux) Select(window, pane string) error {
	err := t.run("select-window", "-t", t.o.target(window))
	if pane != "" {
		err = t.run("select-pane", "-t", pane)
	}
	return err
}

func (t tmuxMux) KillWindow(name string) error { return t.run("kill-window", "-t", t.o.target(name)) }

func (t tmuxMux) KillSession() error { return t.run("kill-session", "-t", t.session()) }

func (t tmuxMux) Attach() error {
	if t.Inside() {
		if !t.check("switch-client", "-t", t.session()) {
			fmt.Fprintf(t.o.Log, "Switch with: tmux switch-client -t %s\n", t.o.SessionName())
		}
		return nil
	}
	return t.o.Runner.Attach(t.o.Project.Root, "tmux", "attach-session", "-t", t.session())
}

func (t tmuxMux) AttachHint() string { return "Attach with: tmux attach -t " + t.o.SessionName() }

func (t tmuxMux) Focus(window string) (*exec.Cmd, error) {
	_ = exec.Command("tmux", "select-window", "-t", t.o.target(window)).Run()
	if t.Inside() {
		return nil, exec.Command("tmux", "switch-client", "-t", t.session()).Run()
	}
	return exec.Command("tmux", "attach-session", "-t", t.session()), nil
}

func (t tmuxMux) Supervisor() Supervisor { return tmuxSupervisor{t.o} }
