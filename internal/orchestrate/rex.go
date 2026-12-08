package orchestrate

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/robertoplancarte/neptuno/internal/procfile"
)

// insideRex reports whether neptuno runs in a Rex terminal, which sets
// REX_BLOCK and REX_SESSION.
func insideRex() bool {
	return os.Getenv("REX_BLOCK") != "" || os.Getenv("REX_SESSION") != ""
}

// rexMux keeps the project's session in Rex (https://www.superlogical.com/rex),
// a terminal with a multiplexer built in. Rex sessions run on its server
// and show in the Rex apps; sessions, windows and blocks (panes) are found
// by their labels. Rex has no terminal client to attach with, so Attach
// focuses the session's window from inside Rex and otherwise says where to
// find it.
type rexMux struct{ o *Orchestrator }

func (r rexMux) run(args ...string) error {
	return r.o.Runner.Run(r.o.Project.Root, "rex", args...)
}

func (r rexMux) check(args ...string) bool {
	return r.o.Runner.Check(r.o.Project.Root, "rex", args...)
}

// session is the Rex session that holds the project's windows. Started
// from a Rex terminal, neptuno takes over that terminal's session instead
// of opening one of its own, and remembers it in .neptuno/run/rex-session
// for neptuno run from elsewhere. A project already running in a session
// named after it (SessionName) stays there.
func (r rexMux) session() string {
	own := r.o.SessionName()
	if saved := r.savedSession(); saved != "" && saved != own && r.check("session", "inspect", saved) {
		return saved
	}
	if current := r.currentSession(); current != "" && current != own && !r.check("session", "inspect", own) {
		return current
	}
	return own
}

// rexSessionFile remembers the session neptuno took over.
func (r rexMux) rexSessionFile() string {
	return r.o.Project.Path(".neptuno", "run", "rex-session")
}

func (r rexMux) savedSession() string {
	b, err := os.ReadFile(r.rexSessionFile())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// currentSession is the label of the Rex session neptuno runs in, or ""
// outside Rex. Rex sets REX_BLOCK in its terminals, and `rex session
// inspect` with no session names the one of that block; REX_SESSION, when
// set, names it outright.
func (r rexMux) currentSession() string {
	current := os.Getenv("REX_SESSION")
	if current == "" && os.Getenv("REX_BLOCK") != "" {
		out, err := r.o.Runner.Output(r.o.Project.Root, "rex", "session", "inspect", "--json")
		if err != nil {
			return ""
		}
		var info struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		}
		_ = json.Unmarshal([]byte(out), &info)
		if info.Label != "" {
			return info.Label
		}
		current = info.ID
	}
	if !strings.HasPrefix(current, "session:") {
		return current
	}
	out, err := r.o.Runner.Output(r.o.Project.Root, "rex", "ls", "--json")
	if err != nil {
		return current
	}
	var ls struct {
		Sessions []struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		} `json:"sessions"`
	}
	_ = json.Unmarshal([]byte(out), &ls)
	for _, s := range ls.Sessions {
		if s.ID == current && s.Label != "" {
			return s.Label
		}
	}
	return current
}

// remember saves a session neptuno took over, for neptuno run from
// elsewhere to find it.
func (r rexMux) remember(session string) error {
	if !r.adopted(session) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(r.rexSessionFile()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(r.rexSessionFile(), []byte(session+"\n"), 0o644)
}

// currentWindow is the ID and label of the Rex window of the block neptuno
// runs in, from REX_BLOCK.
func (r rexMux) currentWindow(session string) (id, label string) {
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return "", ""
	}
	out, err := r.o.Runner.Output(r.o.Project.Root, "rex", "block", "inspect", block, "--json")
	if err != nil {
		return "", ""
	}
	var b struct {
		Block struct {
			WindowID string `json:"window_id"`
		} `json:"block"`
	}
	if json.Unmarshal([]byte(out), &b) != nil || b.Block.WindowID == "" {
		return "", ""
	}
	out, err = r.o.Runner.Output(r.o.Project.Root, "rex", "window", "inspect", "-s", session, b.Block.WindowID, "--json")
	if err != nil {
		return b.Block.WindowID, ""
	}
	var w struct {
		Label string `json:"label"`
	}
	_ = json.Unmarshal([]byte(out), &w)
	return b.Block.WindowID, w.Label
}

// TakeOverTerminal makes the Rex window neptuno runs in the dashboard
// window, when neptuno runs in the project's session and that has no
// dashboard window elsewhere: it names the window after the dashboard and
// reports true, for the dashboard to run right here.
func (r rexMux) TakeOverTerminal() (bool, error) {
	if !insideRex() || os.Getenv("REX_BLOCK") == "" {
		return false, nil
	}
	session := r.session()
	if r.currentSession() != session {
		return false, nil
	}
	id, label := r.currentWindow(session)
	if id == "" {
		return false, nil
	}
	if label == DashboardWindow {
		return true, nil
	}
	if r.check("window", "inspect", "-s", session, DashboardWindow) {
		return false, nil
	}
	if err := r.remember(session); err != nil {
		return false, err
	}
	return true, r.run("window", "rename", "-s", session, id, DashboardWindow)
}

// adopted reports whether the project runs in a session neptuno took over
// rather than one of its own.
func (r rexMux) adopted(session string) bool { return session != r.o.SessionName() }

func (rexMux) Name() string { return "rex" }

func (rexMux) Inside() bool { return insideRex() }

func (r rexMux) HasSession() bool { return r.check("session", "inspect", r.session()) }

func (r rexMux) HasWindow(name string) bool {
	return r.HasSession() && r.check("window", "inspect", "-s", r.session(), name)
}

func (r rexMux) Windows() map[string]bool {
	windows := map[string]bool{}
	if !r.HasSession() {
		return windows
	}
	out, err := r.o.Runner.Output(r.o.Project.Root, "rex", "window", "ls", "-s", r.session(), "--json")
	if err != nil {
		return windows
	}
	var v any
	if json.Unmarshal([]byte(out), &v) == nil {
		for _, label := range jsonLabels(v) {
			windows[label] = true
		}
	}
	return windows
}

// jsonLabels collects the label of every object in v, however Rex nests
// them.
func jsonLabels(v any) []string {
	var out []string
	switch v := v.(type) {
	case map[string]any:
		if l, ok := v["label"].(string); ok && l != "" {
			out = append(out, l)
		}
		for _, child := range v {
			out = append(out, jsonLabels(child)...)
		}
	case []any:
		for _, child := range v {
			out = append(out, jsonLabels(child)...)
		}
	}
	return out
}

func (r rexMux) NewDashboardWindow(command string) error {
	root := r.o.Project.Root
	session := r.session()
	if !r.HasSession() {
		return r.run("new", session, "-c", root, "--window", DashboardWindow, "--", "sh", "-c", command)
	}
	if err := r.remember(session); err != nil {
		return err
	}
	return r.run("window", "new", DashboardWindow, "-s", session, "-c", root, "--focus=false", "--", "sh", "-c", command)
}

// claudeBlock labels the Claude Code block below the dashboard.
const claudeBlock = "claude"

func (r rexMux) SplitClaude(command string, percent int) error {
	return r.run("split", "-s", r.session(), "-w", DashboardWindow, "--split", "below", "--ratio", fmt.Sprint(percent),
		"--focus=false", "--label", claudeBlock, "-c", r.o.Project.Root, "--", "sh", "-c", command)
}

func (r rexMux) ClaudePane() string {
	if r.check("block", "inspect", "-s", r.session(), claudeBlock) {
		return claudeBlock
	}
	return ""
}

func (r rexMux) Select(window, pane string) error {
	err := r.run("window", "focus", "-s", r.session(), window)
	if pane != "" {
		err = r.run("focus", "-s", r.session(), pane)
	}
	return err
}

func (r rexMux) KillWindow(name string) error {
	return r.run("window", "close", "-s", r.session(), name)
}

// KillSession ends the project's session, or in a session neptuno took
// over, closes the dashboard window and leaves the rest.
func (r rexMux) KillSession() error {
	session := r.session()
	if !r.adopted(session) {
		return r.run("kill", session)
	}
	_ = os.Remove(r.rexSessionFile())
	if r.check("window", "inspect", "-s", session, DashboardWindow) {
		return r.run("window", "close", "-s", session, DashboardWindow)
	}
	return nil
}

func (r rexMux) Attach() error {
	if insideRex() && r.currentSession() == r.session() {
		return nil // already there, with the dashboard window focused
	}
	fmt.Fprintln(r.o.Log, r.AttachHint())
	return nil
}

func (r rexMux) AttachHint() string {
	return "Open the " + r.session() + " session in Rex, from its session picker"
}

func (r rexMux) Focus(window string) (*exec.Cmd, error) {
	return nil, exec.Command("rex", "window", "focus", "-s", r.session(), window).Run()
}

func (r rexMux) Supervisor() Supervisor { return rexSupervisor{r} }

// rexSupervisor runs each repo's processes in blocks of a Rex window named
// after the repo, each through `neptuno proc-run`, which runs the process,
// leaves a shell when it exits, runs it again when asked, and records its
// state for Processes. So it reads no Rex output to know how a process is
// doing.
type rexSupervisor struct{ r rexMux }

// blockLabel labels a process's block.
func blockLabel(repo, process string) string { return repo + "/" + process }

// procCommand is the command line of a process's block.
func (s rexSupervisor) procCommand(repo, run string, e procfile.Entry) []string {
	o := s.r.o
	return []string{"--", o.Neptuno, ProcRunCommand, "--root", o.Project.Root, "--repo", repo, "--name", e.Name, "--run", run, "--", e.Command}
}

func (s rexSupervisor) Start(repo, run string, entries []procfile.Entry) error {
	o, r := s.r.o, s.r
	if len(entries) == 0 {
		return fmt.Errorf("%s has no processes to start", repo)
	}
	if err := o.ensureDashboard(); err != nil {
		return err
	}
	clearProcStates(o.Project.Root, repo)
	first := entries[0]
	args := append([]string{"window", "new", repo, "-s", r.session(), "-c", o.Project.Path("repos", repo), "--focus=false"}, s.procCommand(repo, run, first)...)
	if err := r.run(args...); err != nil {
		return err
	}
	if err := r.run("block", "rename", "-s", r.session(), "-w", repo, blockLabel(repo, first.Name)); err != nil {
		return err
	}
	return s.split(repo, run, entries[1:])
}

// split adds a block to the repo's window for each entry, side by side
// for the second, then each below the last.
func (s rexSupervisor) split(repo, run string, entries []procfile.Entry) error {
	r := s.r
	for i, e := range entries {
		dir := "below"
		if i == 0 {
			dir = "right"
		}
		args := append([]string{"split", "-s", r.session(), "-w", repo, "--split", dir, "--focus=false",
			"--label", blockLabel(repo, e.Name), "-c", r.o.Project.Path("repos", repo)}, s.procCommand(repo, run, e)...)
		if err := r.run(args...); err != nil {
			return err
		}
	}
	return nil
}

func (s rexSupervisor) Processes(repo string) ([]Process, bool) {
	states := liveProcStates(s.r.o.Project.Root, repo)
	var out []Process
	for _, st := range states {
		p := Process{Name: st.Name, Status: st.Status}
		if st.Status == ProcRunning {
			p.PID = st.PID
		}
		out = append(out, p)
	}
	return out, len(out) > 0
}

func (s rexSupervisor) Restart(repo, run string, entries []procfile.Entry) error {
	o := s.r.o
	live := map[string]ProcState{}
	for _, st := range liveProcStates(o.Project.Root, repo) {
		live[st.Name] = st
	}
	if len(live) == 0 {
		return s.Start(repo, run, entries)
	}
	var missing []procfile.Entry
	var asked []ProcState
	for _, e := range entries {
		st, ok := live[e.Name]
		if !ok {
			missing = append(missing, e)
			continue
		}
		if err := requestProc(o.Project.Root, repo, e.Name, procRequest{Run: run, Command: e.Command}); err != nil {
			return err
		}
		stopProcGroup(st)
		asked = append(asked, st)
	}
	waitProcsMoved(asked, s.r.o)
	if len(missing) > 0 && !s.r.HasWindow(repo) {
		return s.Start(repo, run, missing)
	}
	return s.split(repo, run, missing)
}

func (s rexSupervisor) Stop(repo string) error {
	o := s.r.o
	states := liveProcStates(o.Project.Root, repo)
	for _, st := range states {
		_ = requestProc(o.Project.Root, repo, st.Name, procRequest{Stop: true})
		stopProcGroup(st)
	}
	deadline := time.Now().Add(stopTimeout)
	for _, st := range states {
		for procAlive(st.Wrapper) && time.Now().Before(deadline) {
			time.Sleep(pollInterval)
		}
		if procAlive(st.Wrapper) {
			fmt.Fprintf(o.Log, "%s:%s did not stop within %s; killing it\n", repo, st.Name, stopTimeout)
			_ = signalGroup(st.PID, syscall.SIGKILL)
			_ = syscall.Kill(st.Wrapper, syscall.SIGKILL)
		}
	}
	clearProcStates(o.Project.Root, repo)
	if s.r.HasWindow(repo) {
		return s.r.KillWindow(repo)
	}
	return nil
}

// stopProcGroup asks what runs in a process's block to stop: the process,
// with SIGTERM as Ctrl-C or overmind would, or the shell it left, with
// SIGHUP.
func stopProcGroup(st ProcState) {
	sig := syscall.SIGTERM
	if st.Status != ProcRunning {
		sig = syscall.SIGHUP
	}
	if st.PID > 0 {
		_ = signalGroup(st.PID, sig)
	}
}

// waitProcsMoved waits for each wrapper to be done with the process or
// shell it ran when asked, killing a process that ignores SIGTERM.
func waitProcsMoved(asked []ProcState, o *Orchestrator) {
	deadline := time.Now().Add(stopTimeout)
	for _, st := range asked {
		for st.PID > 0 && procAlive(st.PID) && time.Now().Before(deadline) {
			time.Sleep(pollInterval)
		}
		if st.PID > 0 && procAlive(st.PID) {
			fmt.Fprintf(o.Log, "%s did not stop within %s; killing it\n", st.Name, stopTimeout)
			_ = signalGroup(st.PID, syscall.SIGKILL)
		}
	}
}
