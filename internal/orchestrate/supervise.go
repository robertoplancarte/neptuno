package orchestrate

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/robertoplancarte/neptuno/internal/procfile"
	"github.com/robertoplancarte/neptuno/internal/procs"
)

// Supervisor runs a repo's Procfile lines, each in a terminal of its own
// that the user can open, and reports on them. Neptuno supervises the
// processes itself, so the supervisor only needs a terminal multiplexer:
// the tmux one gives each repo a window in the project's session and each
// process a pane in it, and another multiplexer, such as Rex, can give
// each process a block and read its exit from the multiplexer's events.
//
// Every process runs with procs.RunEnv set to the run it belongs to, so
// container-exec records it under that run and the next up or restart can
// stop what an earlier run left behind.
type Supervisor interface {
	// Start runs the processes for run, each in its own terminal, in a
	// fresh window for the repo. A process that exits leaves a shell with
	// a note on how to run it again.
	Start(repo, run string, entries []procfile.Entry) error
	// Processes reports the repo's processes. ok is false when it has no
	// window.
	Processes(repo string) (list []Process, ok bool)
	// Restart stops the given processes, waits for them to exit, and runs
	// them again for run, in the same terminals. One whose terminal was
	// closed gets a new one.
	Restart(repo, run string, entries []procfile.Entry) error
	// Stop stops the repo's processes, waits for them to exit, and closes
	// the repo's window.
	Stop(repo string) error
}

// Process is one of a repo's processes.
type Process struct {
	Name string
	// PID is the process's pid while it runs, or 0.
	PID int
	// Status is ProcRunning, ProcExited or ProcDead.
	Status string
}

const (
	// ProcRunning is a process that runs.
	ProcRunning = "running"
	// ProcExited is a process that exited and left a shell in its pane.
	ProcExited = "exited"
	// ProcDead is a process that exited and whose pane has not been given
	// a shell yet, such as while it is being restarted.
	ProcDead = "dead"
)

// stopTimeout is how long Restart and Stop wait for a process to exit
// after SIGTERM before they kill it. container-exec stops the command in
// the container with TERM, then KILL five seconds later.
var stopTimeout = 8 * time.Second

// signalGroup sends sig to the process group whose leader is pid. tmux
// makes each pane's process the leader of its own group. Tests replace it.
var signalGroup = func(pid int, sig syscall.Signal) error {
	return syscall.Kill(-pid, sig)
}

// supervisor is the orchestrator's Supervisor: the one it was given, or
// the multiplexer's.
func (o *Orchestrator) supervisor() Supervisor {
	if o.Supervisor != nil {
		return o.Supervisor
	}
	return o.Mux().Supervisor()
}

// tmux user options neptuno sets on each process's pane, which the
// pane-died hook and Processes read.
const (
	repoOption = "@neptuno_repo"
	procOption = "@neptuno_proc"
	// holdOption is set while neptuno stops a process itself, so the
	// pane-died hook leaves its pane dead instead of opening a shell.
	holdOption = "@neptuno_hold"
)

// tmuxSupervisor runs each repo's processes in panes of a window named
// after the repo, in the project's tmux session.
type tmuxSupervisor struct{ o *Orchestrator }

// procMark starts the command of a process's pane, naming its repo and
// process, so the pane-died hook knows them even when the process exits
// before its pane options are set.
func procMark(repo, process string) string {
	return ": neptuno-proc " + repo + " " + process + "; "
}

// ParseProcMark reads the repo and process from a pane's start command, as
// tmux shows it, or returns ok false when it is not a process's.
func ParseProcMark(command string) (repo, process string, ok bool) {
	_, rest, found := strings.Cut(command, ": neptuno-proc ")
	if !found {
		return "", "", false
	}
	rest, _, _ = strings.Cut(rest, ";")
	f := strings.Fields(rest)
	if len(f) != 2 {
		return "", "", false
	}
	return f[0], f[1], true
}

func (t tmuxSupervisor) tmux(args ...string) error {
	return t.o.Runner.Run(t.o.Project.Root, "tmux", args...)
}

func (t tmuxSupervisor) Start(repo, run string, entries []procfile.Entry) error {
	o := t.o
	if len(entries) == 0 {
		return fmt.Errorf("%s has no processes to start", repo)
	}
	if err := o.ensureDashboard(); err != nil {
		return err
	}
	win := o.target(repo)
	// One tmux command list, so remain-on-exit and the hook are on and the
	// pane is named before a process that fails at once can exit.
	first := entries[0]
	args := []string{"new-window", "-d", "-t", "=" + o.SessionName() + ":", "-n", repo, "-c", o.Project.Path("repos", repo),
		"-e", procs.RunEnv + "=" + run, procMark(repo, first.Name) + first.Command,
		";", "set-option", "-w", "-t", win, "remain-on-exit", "on",
		";", "set-hook", "-w", "-t", win, "pane-died", t.hook(),
		";", "set-option", "-w", "-t", win, "pane-border-status", "top",
		";", "set-option", "-w", "-t", win, "pane-border-format", " #{" + procOption + "} ",
	}
	args = append(args, t.name(win, repo, first.Name)...)
	if err := t.tmux(args...); err != nil {
		return err
	}
	if err := t.split(repo, run, entries[1:]); err != nil {
		return err
	}
	return nil
}

// name labels the active pane of win, the one just created, with its repo
// and process.
func (t tmuxSupervisor) name(win, repo, process string) []string {
	return []string{
		";", "set-option", "-p", "-t", win, repoOption, repo,
		";", "set-option", "-p", "-t", win, procOption, process,
		";", "select-pane", "-t", win, "-T", process,
	}
}

// split adds a pane to the repo's window for each entry, then tiles the
// window. Without -d the new pane becomes the window's active one, so the
// commands after it in the same list name it before it can exit.
func (t tmuxSupervisor) split(repo, run string, entries []procfile.Entry) error {
	o := t.o
	if len(entries) == 0 {
		return nil
	}
	win := o.target(repo)
	for _, e := range entries {
		args := append([]string{"split-window", "-t", win, "-c", o.Project.Path("repos", repo), "-e", procs.RunEnv + "=" + run, procMark(repo, e.Name) + e.Command},
			t.name(win, repo, e.Name)...)
		if err := t.tmux(args...); err != nil {
			return err
		}
		// Each split halves a pane, so tile as they are added to leave
		// room for the next.
		if err := t.tmux("select-layout", "-t", win, "tiled"); err != nil {
			return err
		}
	}
	return t.tmux("select-pane", "-t", win+".{top-left}")
}

// hook is the pane-died hook of a repo's window. A process's pane stays
// when it exits, since the window has remain-on-exit on, and the hook runs
// `neptuno pane-died`, which records why it exited and gives the pane a
// shell, or closes it when the shell itself exited.
func (t tmuxSupervisor) hook() string {
	o := t.o
	return fmt.Sprintf(`run-shell "%s pane-died '#{%s}' '#{socket_path}' '#{pane_id}' '#{%s}' '#{pane_dead_status}' %s '#{%s}'"`,
		procfile.Quote(o.Neptuno), repoOption, procOption, procfile.Quote(o.Project.Root), holdOption)
}

// pane is one of a repo's panes, as list-panes prints it.
type pane struct {
	ID string
	Process
	// deadSince is when its process exited, while the pane is dead.
	deadSince time.Time
	// deadStatus is the exit status of its process, while it is dead.
	deadStatus string
	// held is true while neptuno stops its process itself.
	held bool
	// command is the pane's start command.
	command string
}

// paneSep separates the fields of paneFormat. tmux prints a tab as _ in a
// locale that is not UTF-8, so it is printable.
const paneSep = "|~|"

// paneFormat is what panes asks list-panes for, as parsePanes reads it.
var paneFormat = strings.Join([]string{"#{pane_id}", "#{" + procOption + "}", "#{pane_pid}", "#{pane_dead}",
	"#{pane_dead_time}", "#{pane_dead_status}", "#{" + holdOption + "}", "#{pane_start_command}"}, paneSep)

// deadGrace is how long a pane may stay dead before panes, rather than
// the pane-died hook, gives it its shell. tmux runs the hook once it has
// both seen the pane's terminal close and collected the process's exit
// status, and now and then, for a process that exits right as its pane
// opens, it never collects the status: the pane shows dead with no
// pane_dead_time and no hook runs. Such a pane gets its shell at once; a
// respawned pane has a new pid, so a late hook can't act on it again.
const deadGrace = 2 * time.Second

func (t tmuxSupervisor) panes(repo string) ([]pane, bool) {
	o := t.o
	if !o.hasSession() {
		return nil, false
	}
	list, ok := t.listPanes(repo)
	if !ok {
		return nil, false
	}
	// A pane whose exit the hook missed: do what it would have done.
	tmux := func(args ...string) ([]byte, error) {
		out, err := o.Runner.Output(o.Project.Root, "tmux", args...)
		return []byte(out), err
	}
	var kept []pane
	for _, p := range list {
		if p.Status == ProcDead && !p.held && (p.deadSince.IsZero() || time.Since(p.deadSince) >= deadGrace) {
			if ClosesOnExit(p.command) {
				if _, err := tmux("kill-pane", "-t", p.ID); err == nil {
					continue
				}
			} else if PaneDied(tmux, o.Project.Root, repo, p.ID, p.Name, p.deadStatus) == nil {
				p.Status = ProcExited
			}
		}
		kept = append(kept, p)
	}
	return kept, len(kept) > 0
}

func (t tmuxSupervisor) listPanes(repo string) ([]pane, bool) {
	o := t.o
	out, err := o.Runner.Output(o.Project.Root, "tmux", "list-panes", "-t", o.target(repo), "-F", paneFormat)
	if err != nil {
		return nil, false
	}
	list := parsePanes(out)
	return list, len(list) > 0
}

// parsePanes reads list-panes output in paneFormat, skipping panes that
// are not a process's, such as a shell the user split off.
func parsePanes(out string) []pane {
	var list []pane
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, paneSep, 8)
		if len(f) < 8 {
			continue
		}
		if _, name, ok := ParseProcMark(f[7]); f[1] == "" && ok {
			f[1] = name
		}
		if f[1] == "" {
			continue
		}
		p := pane{ID: f[0], Process: Process{Name: f[1], Status: ProcRunning}, held: f[6] != "", command: f[7]}
		switch {
		case f[3] == "1":
			p.Status = ProcDead
			p.deadStatus = f[5]
			if secs, err := strconv.ParseInt(f[4], 10, 64); err == nil && secs > 0 {
				p.deadSince = time.Unix(secs, 0)
			}
		case strings.Contains(f[7], strings.TrimSpace(deadPaneMark)):
			p.Status = ProcExited
		default:
			p.PID, _ = strconv.Atoi(f[2])
		}
		list = append(list, p)
	}
	return list
}

// PaneDied handles a process's pane whose process exited, as the pane-died
// hook and panes call it: it saves why the process exited when its port or
// pid file was taken, for `neptuno status` to explain, and gives the pane a
// shell on the host with a note on how to run the process again. tmux runs
// tmux commands on the pane's server.
func PaneDied(tmux func(args ...string) ([]byte, error), root, repo, paneID, process, status string) error {
	var notes []string
	if out, err := tmux("capture-pane", "-p", "-J", "-S", "-200", "-t", paneID); err == nil && root != "" {
		if err := RecordExit(root, repo, process, string(out)); err != nil {
			return err
		}
		notes = ExplainExit(root, repo, process, status, string(out))
	}
	_, err := tmux("respawn-pane", "-k", "-t", paneID, DeadPaneCommand(repo, process, status, notes...))
	return err
}

func (t tmuxSupervisor) Processes(repo string) ([]Process, bool) {
	list, ok := t.panes(repo)
	out := make([]Process, len(list))
	for i, p := range list {
		out[i] = p.Process
	}
	return out, ok
}

func (t tmuxSupervisor) Restart(repo, run string, entries []procfile.Entry) error {
	list, ok := t.panes(repo)
	if !ok {
		return t.Start(repo, run, entries)
	}
	byName := map[string]pane{}
	for _, p := range list {
		byName[p.Name] = p
	}
	var stop []pane
	var missing []procfile.Entry
	for _, e := range entries {
		if p, ok := byName[e.Name]; ok {
			stop = append(stop, p)
		} else {
			missing = append(missing, e)
		}
	}
	if err := t.tmux("set-hook", "-w", "-t", t.o.target(repo), "pane-died", t.hook()); err != nil {
		return err
	}
	t.stop(repo, stop)
	for _, e := range entries {
		p, ok := byName[e.Name]
		if !ok {
			continue
		}
		if err := t.tmux("respawn-pane", "-k", "-t", p.ID, "-c", t.o.Project.Root, "-e", procs.RunEnv+"="+run, procMark(repo, e.Name)+e.Command,
			";", "set-option", "-p", "-u", "-t", p.ID, holdOption); err != nil {
			return err
		}
	}
	return t.split(repo, run, missing)
}

// stop sends SIGTERM to the running processes among list, the way Ctrl-C
// would stop them, and waits for them to exit, killing those
// that don't within stopTimeout. Their panes stay, dead.
func (t tmuxSupervisor) stop(repo string, list []pane) {
	waiting := map[string]bool{}
	for _, p := range list {
		if p.Status != ProcRunning || p.PID <= 0 {
			continue
		}
		if err := t.tmux("set-option", "-p", "-t", p.ID, holdOption, "1"); err != nil {
			continue
		}
		if signalGroup(p.PID, syscall.SIGTERM) == nil {
			waiting[p.ID] = true
		}
	}
	deadline := time.Now().Add(stopTimeout)
	for len(waiting) > 0 {
		now, _ := t.panes(repo)
		left := map[string]bool{}
		for _, p := range now {
			if waiting[p.ID] && p.Status == ProcRunning {
				left[p.ID] = true
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			for _, p := range now {
				if left[p.ID] {
					fmt.Fprintf(t.o.Log, "%s:%s did not stop within %s; killing it\n", repo, p.Name, stopTimeout)
					_ = signalGroup(p.PID, syscall.SIGKILL)
				}
			}
			return
		}
		waiting = left
		time.Sleep(pollInterval)
	}
}

func (t tmuxSupervisor) Stop(repo string) error {
	list, ok := t.panes(repo)
	if ok {
		t.stop(repo, list)
	}
	if !t.o.hasWindow(repo) {
		return nil
	}
	return t.tmux("kill-window", "-t", t.o.target(repo))
}
