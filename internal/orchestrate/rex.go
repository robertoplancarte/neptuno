package orchestrate

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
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

func (r rexMux) session() string { return r.o.SessionName() }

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
	if !r.HasSession() {
		return r.run("new", r.session(), "-c", root, "--window", DashboardWindow, "--", "sh", "-c", command)
	}
	return r.run("window", "new", DashboardWindow, "-s", r.session(), "-c", root, "--focus=false", "--", "sh", "-c", command)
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

func (r rexMux) KillSession() error { return r.run("kill", r.session()) }

func (r rexMux) Attach() error {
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

// rexSupervisor runs each repo's processes in a Rex window named after
// the repo. The window shows a shell in the repo's directory, and the
// processes run in blocks of one floating layer that starts minimized, so
// they keep out of the way until opened from Rex. Rex keeps at least one
// block of a window visible, which is what the shell is for. Each process
// runs through `neptuno proc-run`, which runs it, leaves a shell when it
// exits, runs it again when asked, and records its state for Processes.
// So it reads no Rex output to know how a process is doing.
type rexSupervisor struct{ r rexMux }

// blockLabel labels a process's block.
func blockLabel(repo, process string) string { return repo + "/" + process }

// procArgs is the command line a process's block runs.
func (s rexSupervisor) procArgs(repo, run string, e procfile.Entry) []string {
	o := s.r.o
	return []string{o.Neptuno, ProcRunCommand, "--root", o.Project.Root, "--repo", repo, "--name", e.Name, "--run", run, "--", e.Command}
}

// procCommand is procArgs as the end of a rex command line.
func (s rexSupervisor) procCommand(repo, run string, e procfile.Entry) []string {
	return append([]string{"--"}, s.procArgs(repo, run, e)...)
}

// procLayerBounds places the processes' floating layer, as fractions of
// the window, for when it is opened.
var procLayerBounds = []float64{0.05, 0.05, 0.9, 0.9}

func (s rexSupervisor) Start(repo, run string, entries []procfile.Entry) error {
	o, r := s.r.o, s.r
	if len(entries) == 0 {
		return fmt.Errorf("%s has no processes to start", repo)
	}
	if err := o.ensureDashboard(); err != nil {
		return err
	}
	clearProcStates(o.Project.Root, repo)
	out, err := o.Runner.Output(o.Project.Root, "rex", "window", "new", repo, "-s", r.session(), "-c", o.Project.Path("repos", repo), "--focus=false")
	if err != nil {
		return err
	}
	window := strings.TrimSpace(out)
	if err := r.run("block", "rename", "-s", r.session(), "-w", repo, repo); err != nil {
		return err
	}
	if err := s.minimizedLayer(window, repo, run, entries); err != nil {
		fmt.Fprintf(o.Log, "Rex did not start %s's processes minimized (%v); starting them beside its shell\n", repo, err)
		return s.split(repo, run, "", entries)
	}
	return nil
}

// minimizedLayer starts the entries in one floating layer of the window,
// laid out by procLayout, and minimizes it.
func (s rexSupervisor) minimizedLayer(window, repo, run string, entries []procfile.Entry) error {
	o, r := s.r.o, s.r
	if !strings.HasPrefix(window, "window:") {
		return fmt.Errorf("rex window new printed %q, not a window ID", window)
	}
	params, err := json.Marshal(map[string]any{
		"window_id": window,
		"bounds":    procLayerBounds,
		"focus":     false,
		"layout":    s.procLayout(repo, run, entries),
	})
	if err != nil {
		return err
	}
	out, err := o.Runner.Output(o.Project.Root, "rex", "api", "call", "-s", r.session(), "session.new_layer", string(params))
	if err != nil {
		return err
	}
	var layer struct {
		LayerID string `json:"layer_id"`
	}
	if err := json.Unmarshal([]byte(out), &layer); err != nil || layer.LayerID == "" {
		return fmt.Errorf("session.new_layer printed %q, not a layer ID", strings.TrimSpace(out))
	}
	state, _ := json.Marshal(map[string]any{"layer_id": layer.LayerID, "state": "minimized"})
	if err := r.run("api", "call", "-s", r.session(), "session.set_layer_state", string(state)); err != nil {
		fmt.Fprintf(o.Log, "Rex did not minimize %s's processes: %v\n", repo, err)
	}
	return nil
}

// procLayout lays the entries out as Rex's split layout: the first on the
// left and the rest stacked evenly on the right.
func (s rexSupervisor) procLayout(repo, run string, entries []procfile.Entry) map[string]any {
	block := func(e procfile.Entry) map[string]any {
		return map[string]any{"block": map[string]any{
			"flavor": "com.superlogical.terminal.shell",
			"label":  blockLabel(repo, e.Name),
			"options": map[string]any{
				"command": s.procArgs(repo, run, e),
				"cwd":     s.r.o.Project.Root,
			},
		}}
	}
	var stack func(rest []procfile.Entry) map[string]any
	stack = func(rest []procfile.Entry) map[string]any {
		if len(rest) == 1 {
			return block(rest[0])
		}
		return map[string]any{"split": map[string]any{
			"direction": "vertical", "ratio": 1 / float64(len(rest)),
			"before": block(rest[0]), "after": stack(rest[1:]),
		}}
	}
	if len(entries) == 1 {
		return block(entries[0])
	}
	return map[string]any{"split": map[string]any{
		"direction": "horizontal", "ratio": 0.5,
		"before": block(entries[0]), "after": stack(entries[1:]),
	}}
}

// split adds a block for each entry, each below the last, after the block
// labelled after, which puts them in that block's layer, or with no after
// in the repo's window, the first beside its shell.
func (s rexSupervisor) split(repo, run, after string, entries []procfile.Entry) error {
	r := s.r
	for _, e := range entries {
		target, dir := []string{"-b", after}, "below"
		if after == "" {
			target, dir = []string{"-w", repo}, "right"
		}
		args := append(append([]string{"split", "-s", r.session()}, target...), "--split", dir, "--focus=false",
			"--label", blockLabel(repo, e.Name), "-c", r.o.Project.Root)
		if err := r.run(append(args, s.procCommand(repo, run, e)...)...); err != nil {
			return err
		}
		after = blockLabel(repo, e.Name)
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
	var last string
	for name := range live {
		last = blockLabel(repo, name)
	}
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
		last = blockLabel(repo, e.Name)
	}
	waitProcsMoved(asked, s.r.o)
	if len(missing) > 0 && !s.r.HasWindow(repo) {
		return s.Start(repo, run, missing)
	}
	// New processes join a running one's block, in its minimized layer.
	return s.split(repo, run, last, missing)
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
