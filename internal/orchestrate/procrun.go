package orchestrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/mattn/go-isatty"
	"github.com/robertoplancarte/neptuno/internal/procs"
	"golang.org/x/sys/unix"
)

// ProcRunCommand is the hidden neptuno subcommand that runs one process in
// a multiplexer's terminal for a Supervisor that, like Rex's, has no hook
// for a process that exits: see RunProc.
const ProcRunCommand = "proc-run"

// ProcState is what a process's wrapper records about it, in
// .neptuno/run/<repo>.procs/<name>.json.
type ProcState struct {
	Name string `json:"name"`
	// Wrapper is the pid of `neptuno proc-run`.
	Wrapper int `json:"wrapper"`
	// PID is the pid, and process group, of the process while it runs,
	// or of the shell it left after it exited.
	PID int `json:"pid"`
	// Status is ProcRunning or ProcExited.
	Status string `json:"status"`
	// Exit is the process's exit status, once it exited.
	Exit int    `json:"exit,omitempty"`
	Run  string `json:"run"`
}

// procRequest asks a wrapper, through <name>.request, what to do once what
// it runs exits: run the process again, for run and with command, or stop.
type procRequest struct {
	Run     string `json:"run,omitempty"`
	Command string `json:"command,omitempty"`
	Stop    bool   `json:"stop,omitempty"`
}

func procDir(root, repo string) string {
	return filepath.Join(root, ".neptuno", "run", repo+".procs")
}

func procStateFile(root, repo, name string) string {
	return filepath.Join(procDir(root, repo), name+".json")
}

func procRequestFile(root, repo, name string) string {
	return filepath.Join(procDir(root, repo), name+".request")
}

// procAlive reports whether pid runs. Neptuno and the wrappers run on the
// same machine.
func procAlive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}

// liveProcStates reads the states of the repo's processes whose wrapper
// still runs, by name.
func liveProcStates(root, repo string) []ProcState {
	files, _ := filepath.Glob(filepath.Join(procDir(root, repo), "*.json"))
	var out []ProcState
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var st ProcState
		if json.Unmarshal(b, &st) != nil || !procAlive(st.Wrapper) {
			continue
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// clearProcStates removes the repo's process states and requests.
func clearProcStates(root, repo string) {
	_ = os.RemoveAll(procDir(root, repo))
}

func requestProc(root, repo, name string, req procRequest) error {
	b, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(procDir(root, repo), 0o755); err != nil {
		return err
	}
	return os.WriteFile(procRequestFile(root, repo, name), b, 0o644)
}

// takeRequest reads and removes the wrapper's request, if there is one.
func takeRequest(root, repo, name string) (procRequest, bool) {
	path := procRequestFile(root, repo, name)
	b, err := os.ReadFile(path)
	if err != nil {
		return procRequest{}, false
	}
	_ = os.Remove(path)
	var req procRequest
	return req, json.Unmarshal(b, &req) == nil
}

// ProcRunOptions configures RunProc.
type ProcRunOptions struct {
	Root, Repo, Name, Run string
	// Command is the Procfile line's command, run with sh -c.
	Command string
	// Capture returns the terminal's recent output, so a process that
	// exited because its port was taken can be explained. Nil skips that.
	Capture func() string
	// Shell is the shell left after the process exits, $SHELL when empty.
	Shell string
	// Stdin, Stdout and Stderr are the terminal; the os ones when nil.
	Stdin          *os.File
	Stdout, Stderr io.Writer
}

// RunProc runs a Procfile line in its terminal, as overmind's tmux window
// or tmux's pane-died hook would: the process gets the terminal, so Ctrl-C,
// debuggers and REPLs work; when it exits, it records why and leaves a
// shell with a note on how to run it again. `neptuno restart` asks it,
// through a request file and a signal to what it runs, to run the process
// again in the same terminal, and Stop asks it to end. It records the
// process's state for the Supervisor throughout, and returns once it is
// done: the terminal then closes.
func RunProc(opts ProcRunOptions) error {
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if opts.Shell == "" {
		opts.Shell = os.Getenv("SHELL")
	}
	if opts.Shell == "" {
		opts.Shell = "/bin/sh"
	}
	if err := os.MkdirAll(procDir(opts.Root, opts.Repo), 0o755); err != nil {
		return err
	}
	// The wrapper stays out of the way of the terminal's signals, which
	// go to the process it runs, and hands signals it is sent to it. It
	// ignores SIGTTOU so it can take the terminal back; the process
	// inherits that, which only lets it write to the terminal from the
	// background.
	signal.Ignore(syscall.SIGTTOU)
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	defer os.Remove(procStateFile(opts.Root, opts.Repo, opts.Name))

	tty := isatty.IsTerminal(opts.Stdin.Fd())
	if tty {
		reportDir(opts.Stdout, procWorkDir(opts))
	}
	command, run := opts.Command, opts.Run
	for {
		code, err := runForeground(opts, tty, sigs, run, ProcRunning, 0, "sh", "-c", command)
		if err != nil {
			return err
		}
		if req, ok := takeRequest(opts.Root, opts.Repo, opts.Name); ok {
			if req.Stop {
				return nil
			}
			command, run = req.Command, req.Run
			continue
		}
		output := ""
		if opts.Capture != nil {
			output = opts.Capture()
			if err := RecordExit(opts.Root, opts.Repo, opts.Name, output); err != nil {
				fmt.Fprintf(opts.Stderr, "neptuno: %v\n", err)
			}
		}
		fmt.Fprintln(opts.Stdout)
		for _, hint := range ExplainExit(opts.Root, opts.Repo, opts.Name, fmt.Sprint(code), output) {
			fmt.Fprintln(opts.Stdout, hint)
		}
		fmt.Fprintf(opts.Stdout, "%s\n\n", exitNote(opts.Repo, opts.Name, fmt.Sprint(code)))
		if _, err := runForeground(opts, tty, sigs, run, ProcExited, code, opts.Shell); err != nil {
			return err
		}
		req, ok := takeRequest(opts.Root, opts.Repo, opts.Name)
		if !ok || req.Stop {
			return nil
		}
		command, run = req.Command, req.Run
	}
}

// exitNote says that a process exited and how to run it again.
func exitNote(repo, process, status string) string {
	exited := "exited"
	if status != "" {
		exited += " with status " + status
	}
	return fmt.Sprintf("%s %s. Run it again with: neptuno restart %s:%s", process, exited, repo, process)
}

// procWorkDir is where a process and the shell it leaves run: the repo's
// folder, so a pane opened beside it starts there too, or the project root
// without one.
func procWorkDir(opts ProcRunOptions) string {
	dir := filepath.Join(opts.Root, "repos", opts.Repo)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return opts.Root
	}
	return dir
}

// reportDir tells the terminal the directory of what runs in it, with the
// OSC 7 sequence, which terminals such as Rex use to start a pane split
// from it there. A process that runs in a container never says itself.
func reportDir(w io.Writer, dir string) {
	host, _ := os.Hostname()
	u := url.URL{Scheme: "file", Host: host, Path: dir}
	fmt.Fprintf(w, "\x1b]7;%s\x07", u.String())
}

// runForeground runs a command in its own process group, in the
// terminal's foreground, records it as status, and returns its exit
// status. Signals the wrapper is sent go to the group; a hangup, the
// terminal going away, ends it.
func runForeground(opts ProcRunOptions, tty bool, sigs chan os.Signal, run, status string, exit int, name string, args ...string) (int, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = procWorkDir(opts)
	cmd.Env = append(os.Environ(), procs.RunEnv+"="+run)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = opts.Stdin, opts.Stdout, opts.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if tty {
		cmd.SysProcAttr.Foreground = true
		cmd.SysProcAttr.Ctty = 0
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	st := ProcState{Name: opts.Name, Wrapper: os.Getpid(), PID: pid, Status: status, Exit: exit, Run: run}
	if err := writeProcState(opts, st); err != nil {
		fmt.Fprintf(opts.Stderr, "neptuno: %v\n", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
wait:
	for {
		select {
		case err = <-done:
			break wait
		case s := <-sigs:
			switch s {
			case syscall.SIGTERM, syscall.SIGHUP:
				_ = syscall.Kill(-pid, s.(syscall.Signal))
			}
			if s == syscall.SIGHUP {
				_ = takeOrStop(opts)
			}
		}
	}
	if tty {
		// Take the terminal back for the shell or the next run.
		_ = unix.IoctlSetPointerInt(int(opts.Stdin.Fd()), unix.TIOCSPGRP, syscall.Getpgrp())
	}
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			code = 128 + int(ws.Signal())
		}
	} else if err != nil {
		return 0, err
	}
	return code, nil
}

// takeOrStop makes a hangup, which means the terminal closed, end the
// wrapper once what it runs exits.
func takeOrStop(opts ProcRunOptions) error {
	if _, err := os.Stat(procRequestFile(opts.Root, opts.Repo, opts.Name)); err == nil {
		return nil
	}
	return requestProc(opts.Root, opts.Repo, opts.Name, procRequest{Stop: true})
}

func writeProcState(opts ProcRunOptions, st ProcState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	path := procStateFile(opts.Root, opts.Repo, opts.Name)
	tmp := path + ".tmp" + strings.TrimPrefix(fmt.Sprint(os.Getpid()), "-")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
