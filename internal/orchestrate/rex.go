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
// outside Rex. It comes from REX_SESSION when set; Rex terminals set only
// REX_BLOCK and REX_SERVER, so otherwise `rex whoami` says which session
// the block is in.
func (r rexMux) currentSession() string {
	current := os.Getenv("REX_SESSION")
	if current == "" && os.Getenv("REX_BLOCK") != "" {
		current = r.whoamiSession()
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

// whoamiSession is the ID of the session `rex whoami --json` reports for
// this terminal's block, or "".
func (r rexMux) whoamiSession() string {
	out, err := r.o.Runner.Output(r.o.Project.Root, "rex", "whoami", "--json")
	if err != nil {
		return ""
	}
	var v any
	if json.Unmarshal([]byte(out), &v) != nil {
		return ""
	}
	return firstSessionID(v)
}

// firstSessionID finds the first session ID (session:<uuid>) in v, however
// Rex nests it.
func firstSessionID(v any) string {
	switch v := v.(type) {
	case string:
		if strings.HasPrefix(v, "session:") {
			return v
		}
	case map[string]any:
		for _, k := range []string{"session_id", "session"} {
			if id := firstSessionID(v[k]); id != "" {
				return id
			}
		}
		for _, child := range v {
			if id := firstSessionID(child); id != "" {
				return id
			}
		}
	case []any:
		for _, child := range v {
			if id := firstSessionID(child); id != "" {
				return id
			}
		}
	}
	return ""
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
	if r.adopted(session) {
		if err := os.MkdirAll(filepath.Dir(r.rexSessionFile()), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(r.rexSessionFile(), []byte(session+"\n"), 0o644); err != nil {
			return err
		}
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
	args := append([]string{"window", "new", repo, "-s", r.session(), "-c", o.Project.Root, "--focus=false"}, s.procCommand(repo, run, first)...)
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
			"--label", blockLabel(repo, e.Name), "-c", r.o.Project.Root}, s.procCommand(repo, run, e)...)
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
