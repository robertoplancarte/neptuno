package orchestrate

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/state"
)

// fakeRunner records commands and pretends tmux sessions and overmind
// daemons exist once created.
type fakeRunner struct {
	cmds     []string
	sessions bool
	windows  map[string]bool
	// overminds holds the sockets of running overmind daemons.
	overminds map[string]bool
	// containers maps a service to the IDs `docker compose ps` returns on
	// successive calls.
	containers map[string][]string
	// overmindWindows is what list-windows prints for overmind's session.
	overmindWindows string
	// rexFails holds the rex API methods that fail.
	rexFails map[string]bool
	// missing holds programs LookPath does not find.
	missing map[string]bool
	// execs records docker compose exec commands, without their script.
	execs []string
	// execOut is what docker compose exec prints.
	execOut string
	// ps is what ps prints.
	ps string
	// panes is what list-panes prints for the dashboard window: each
	// pane's ID and start command.
	panes string
	// alive holds the pids `kill -0` finds.
	alive map[int]bool
	// statuses are what `overmind status` prints on successive calls; the
	// last one repeats.
	statuses []string
	// nos are the commands Check fails, as "name args...".
	nos map[string]bool
}

func (f *fakeRunner) Run(dir, name string, args ...string) error {
	f.cmds = append(f.cmds, name+" "+strings.Join(args, " "))
	if name == "rex" {
		f.nos = nil // what was missing exists now
	}
	if name == "tmux" && args[0] == "kill-window" {
		target := args[len(args)-1]
		delete(f.windows, target[strings.LastIndex(target, ":")+1:])
	}
	if name == "tmux" && args[0] == "split-window" {
		f.panes += "%9" + paneSep + args[len(args)-1] + "\n"
	}
	if name == "tmux" && (args[0] == "new-session" || args[0] == "new-window") {
		f.sessions = true
		for i, a := range args {
			if a == "-n" {
				f.windows[args[i+1]] = true
			}
		}
	}
	return nil
}

func (f *fakeRunner) Check(dir, name string, args ...string) bool {
	if f.nos[name+" "+strings.Join(args, " ")] {
		return false
	}
	if name == "overmind" {
		sock := args[len(args)-1]
		switch args[0] {
		case "status":
			return f.overminds[sock]
		case "quit":
			f.cmds = append(f.cmds, name+" "+strings.Join(args, " "))
			ok := f.overminds[sock]
			delete(f.overminds, sock)
			return ok
		}
	}
	if name == "kill" && args[0] == "-0" {
		pid, _ := strconv.Atoi(args[1])
		return f.alive[pid]
	}
	if name == "kill" {
		if args[0] == "-TERM" || args[0] == "-KILL" {
			pid, _ := strconv.Atoi(args[1])
			delete(f.alive, pid)
		}
		f.cmds = append(f.cmds, name+" "+strings.Join(args, " "))
		return true
	}
	if name != "tmux" {
		return true
	}
	if args[0] == "switch-client" {
		f.cmds = append(f.cmds, name+" "+strings.Join(args, " "))
		return true
	}
	switch args[0] {
	case "has-session":
		return f.sessions
	case "list-panes":
		target := args[len(args)-1]
		return f.windows[target[strings.LastIndex(target, ":")+1:]]
	}
	return false
}

func (f *fakeRunner) Output(dir, name string, args ...string) (string, error) {
	if name == "rex" && args[0] == "window" && args[1] == "inspect" {
		return `{"window_id":"window:` + args[4] + `","label":"` + args[4] + `"}`, nil
	}
	if name == "rex" && (args[0] == "api" || args[0] == "window" && args[1] == "new") {
		if args[0] == "api" && f.rexFails[args[4]] {
			f.cmds = append(f.cmds, name+" "+strings.Join(args, " "))
			return "", errors.New("rex failed")
		}
		_ = f.Run(dir, name, args...)
		if args[0] == "window" {
			return "window:" + args[2] + "\n", nil
		}
		if args[4] == "session.new_layer" {
			return `{"layer_id":"layer:1","block_ids":["block:1"],"revision":3}` + "\n", nil
		}
		return `{"revision":4}`, nil
	}
	if name == "overmind" && args[0] == "start" {
		f.cmds = append(f.cmds, name+" "+strings.Join(args, " "))
		for i, a := range args {
			if a == "-s" {
				f.overminds[args[i+1]] = true
			}
		}
		return "", nil
	}
	if name == "overmind" && args[0] == "status" && len(f.statuses) > 0 {
		out := f.statuses[0]
		if len(f.statuses) > 1 {
			f.statuses = f.statuses[1:]
		}
		return out, nil
	}
	if name == "tmux" && args[0] == "list-panes" {
		return strings.TrimSpace(f.panes), nil
	}
	if name == "tmux" && slices.Contains(args, "list-windows") {
		return f.overmindWindows, nil
	}
	if name == "ps" {
		return f.ps, nil
	}
	if name == "docker" && len(args) > 1 && args[1] == "exec" {
		f.execs = append(f.execs, name+" "+strings.Join(args[:len(args)-1], " "))
		return f.execOut, nil
	}
	svc := args[len(args)-1]
	ids := f.containers[svc]
	if len(ids) == 0 {
		return "", nil
	}
	f.containers[svc] = ids[1:]
	return ids[0], nil
}

func (f *fakeRunner) Attach(dir, name string, args ...string) error {
	f.cmds = append(f.cmds, "attach: "+name+" "+strings.Join(args, " "))
	return nil
}

func (f *fakeRunner) LookPath(name string) error {
	if f.missing[name] {
		return errors.New("not found")
	}
	return nil
}

func setup(t *testing.T) (*Orchestrator, *fakeRunner) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"compose.yml": `name: acme
services:
  postgres: {image: postgres:17}
  valkey: {image: valkey/valkey:8}
  api:
    build: dockerfiles/api
    env_file: .neptuno/env/api.env
    depends_on: [postgres]
  web:
    build: dockerfiles/web
    depends_on: [api, valkey]
`,
		"neptuno.yml":                   "repos:\n  docs:\n    run: host\n",
		"environments/_shared/base.env": "DATABASE_HOST=postgres\n",
		"environments/api/base.env":     "PORT=3000\n",
		"environments/api/staging.env":  "API_URL=https://staging.example\n",
		"procfiles/api/Procfile":        "web: bin/rails s -b 0.0.0.0\nworker: bin/jobs\n",
		"procfiles/docs/Procfile":       "docs: npm run dev\n",
		"repos/api/README":              "",
		"repos/web/README":              "",
		"repos/docs/README":             "",
	}
	for path, content := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, err := project.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRunner{windows: map[string]bool{}, overminds: map[string]bool{}, containers: map[string][]string{}}
	o := &Orchestrator{Project: p, Runner: f, Log: io.Discard, Neptuno: "/bin/neptuno", Supervisor: newFakeSupervisor()}
	o.Multiplexer = tmuxMux{o}
	return o, f
}

func TestUp(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)
	if err := state.Save(o.Project.Root, state.State{RepoEnv: map[string]string{"api": "staging"}}); err != nil {
		t.Fatal(err)
	}

	if err := o.Up(UpOptions{Selected: []string{"web", "docs"}, Set: map[string]string{"DEBUG": "1"}}); err != nil {
		t.Fatal(err)
	}

	root := o.Project.Root
	var got []string
	for _, c := range f.cmds {
		got = append(got, strings.ReplaceAll(c, root, "ROOT"))
	}
	want := []string{
		"docker compose up --detach postgres api valkey web",
		"tmux new-session -d -s neptuno-acme -n neptuno -c ROOT /bin/neptuno dashboard",
		claudeSplit("ROOT"),
		"attach: tmux attach-session -t =neptuno-acme",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	sup := fakeSup(o)
	if want := []string{"stop api", "start api web,worker", "stop docs", "start docs docs"}; !reflect.DeepEqual(sup.calls, want) {
		t.Errorf("supervisor calls = %q, want %q", sup.calls, want)
	}
	if sup.runs[0] == "" || sup.runs[0] != o.currentRun("api") || sup.runs[1] != o.currentRun("docs") {
		t.Errorf("runs = %q, recorded %q and %q", sup.runs, o.currentRun("api"), o.currentRun("docs"))
	}

	procfile := read(t, filepath.Join(root, ".neptuno/procfiles/api/Procfile"))
	if !strings.Contains(procfile, "web: exec /bin/neptuno container-exec api web 'bin/rails s -b 0.0.0.0'\n") {
		t.Errorf("api Procfile not wrapped:\n%s", procfile)
	}
	if err := os.MkdirAll(filepath.Join(root, "dockerfiles/api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dockerfiles/api/entrypoint.sh"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := o.writeProcfile("api"); err != nil {
		t.Fatal(err)
	}
	if procfile := read(t, filepath.Join(root, ".neptuno/procfiles/api/Procfile")); !strings.Contains(procfile, "container-exec --wait-for-entrypoint api web") {
		t.Errorf("api has an entrypoint.sh but its processes do not wait for it:\n%s", procfile)
	}
	if docs := read(t, filepath.Join(root, ".neptuno/procfiles/docs/Procfile")); !strings.Contains(docs, "docs: exec /bin/neptuno host-exec docs 'npm run dev'") {
		t.Errorf("docs Procfile not wrapped for host mode:\n%s", docs)
	}
	if _, err := os.Stat(filepath.Join(root, ".neptuno/procfiles/web/Procfile")); err == nil {
		t.Error("web has no Procfile but one was generated")
	}

	apiEnv := read(t, filepath.Join(root, ".neptuno/env/api.env"))
	for _, want := range []string{"DATABASE_HOST=postgres", "PORT=3000", "API_URL=https://staging.example", "DEBUG=1"} {
		if !strings.Contains(apiEnv, want+"\n") {
			t.Errorf("api.env missing %s:\n%s", want, apiEnv)
		}
	}
	// Repos outside the selection still get env files so compose loads.
	if _, err := os.Stat(filepath.Join(root, ".neptuno/env/web.env")); err != nil {
		t.Error("web.env not written")
	}

	st, err := state.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.LastUp, []string{"web", "docs"}) || st.RepoEnv["api"] != "staging" {
		t.Errorf("state = %+v", st)
	}
}

func TestUpSkipsRunningWindowsAndSwitchesInsideTmux(t *testing.T) {
	t.Setenv("TMUX", "/tmp/tmux-0/default,1,0")
	o, f := setup(t)
	f.sessions, f.windows["api"] = true, true
	fakeSup(o).running("api", "web", "worker")

	if err := o.Up(UpOptions{Selected: []string{"api"}}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"docker compose up --detach postgres api",
		"tmux new-window -d -b -t =neptuno-acme:^ -n neptuno -c " + o.Project.Root + " /bin/neptuno dashboard",
		claudeSplit(o.Project.Root),
		"tmux switch-client -t =neptuno-acme",
	}
	if !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
	if calls := fakeSup(o).calls; calls != nil {
		t.Errorf("restarted running processes: %q", calls)
	}
}

func TestUpRestartsProcessesWhenContainerIsRecreated(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)
	f.sessions, f.windows["api"] = true, true
	fakeSup(o).running("api", "web", "worker")
	f.containers["api"] = []string{"old", "new"}

	if err := o.Up(UpOptions{Selected: []string{"api"}, Detach: true}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"stop api", "start api web,worker"}; !reflect.DeepEqual(fakeSup(o).calls, want) {
		t.Errorf("supervisor calls = %q, want %q", fakeSup(o).calls, want)
	}
}

func TestUpServicesOnlySkipsTmux(t *testing.T) {
	o, f := setup(t)
	if err := o.Up(UpOptions{Selected: []string{"postgres"}}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"docker compose up --detach postgres"}; !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands = %v, want %v", f.cmds, want)
	}
}

func TestDown(t *testing.T) {
	o, f := setup(t)
	f.sessions, f.windows["api"] = true, true
	fakeSup(o).running("api", "web")
	if err := o.setRun("api", "r1"); err != nil {
		t.Fatal(err)
	}

	if err := o.Down([]string{"api"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"docker compose stop api"}; !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
	if want := []string{"stop api"}; !reflect.DeepEqual(fakeSup(o).calls, want) {
		t.Errorf("supervisor calls = %q, want %q", fakeSup(o).calls, want)
	}
	if o.currentRun("api") != "" {
		t.Error("down left api's run recorded, so restart would start it again")
	}

	f.cmds = nil
	if err := o.Down(nil); err != nil {
		t.Fatal(err)
	}
	if last := f.cmds[len(f.cmds)-1]; last != "docker compose down" {
		t.Errorf("Down() ended with %q, want docker compose down", last)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestUpSweepsEarlierRuns checks that processes started afresh get a new
// run ID, and that the container is swept of every other run's processes
// first; and that up and restart, with the processes running, sweep for the
// run they find.
func TestUpSweepsEarlierRuns(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)
	var log strings.Builder
	o.Log = &log
	f.execOut = "web\nweb\nworker\n"
	if err := o.Up(UpOptions{Selected: []string{"api", "docs"}, Detach: true}); err != nil {
		t.Fatal(err)
	}
	run := o.currentRun("api")
	if run == "" {
		t.Fatal("no run recorded for api")
	}
	if o.currentRun("docs") == "" {
		t.Error("no run recorded for docs")
	}
	if got := fakeSup(o).runs[0]; got != run {
		t.Errorf("processes started for run %q, want %q", got, run)
	}
	want := []string{"docker compose exec -T -e NEPTUNO_RUN=" + run + " api sh -c"}
	if !reflect.DeepEqual(f.execs, want) {
		t.Errorf("execs = %q, want %q (host repos are not swept)", f.execs, want)
	}
	if !strings.Contains(log.String(), "Stopped web, worker in api's container, left running by an earlier run") {
		t.Errorf("log:\n%s", log.String())
	}

	// The processes run now: up leaves them and sweeps for their run.
	f.execs = nil
	if err := o.Up(UpOptions{Selected: []string{"api"}, Detach: true}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.execs, want) || o.currentRun("api") != run {
		t.Errorf("second up: execs = %q, run %s, want %q, %s", f.execs, o.currentRun("api"), want, run)
	}

	f.execs = nil
	if err := o.Restart("api", "", RestartOptions{}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.execs, want) {
		t.Errorf("restart: execs = %q, want %q", f.execs, want)
	}
}

func TestDeadPaneCommand(t *testing.T) {
	cmd := DeadPaneCommand("shop", "web", "130")
	out, err := exec.Command("sh", "-c", cmd).Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := "\nweb exited with status 130. Run it again with: neptuno restart shop:web\n\n"; string(out) != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestRestart(t *testing.T) {
	o, _ := setup(t)
	sup := fakeSup(o)
	if err := o.Restart("api", "web", RestartOptions{}); err == nil {
		t.Error("restarted api although it is not running")
	}
	sup.running("api", "web", "worker")
	if err := o.setRun("api", "r1"); err != nil {
		t.Fatal(err)
	}
	if err := o.Restart("api", "web", RestartOptions{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"restart api web"}; !reflect.DeepEqual(sup.calls, want) || sup.runs[0] != "r1" {
		t.Errorf("supervisor calls = %q runs %q, want %q in r1", sup.calls, sup.runs, want)
	}
	if err := o.Restart("api", "nope", RestartOptions{}); err == nil || !strings.Contains(err.Error(), "web, worker") {
		t.Errorf("unknown process: %v", err)
	}
}

// TestRestartReopensAClosedWindow checks that a repo whose window was
// closed, by exiting the shells its processes left, starts again.
func TestRestartReopensAClosedWindow(t *testing.T) {
	t.Setenv("TMUX", "")
	o, _ := setup(t)
	var log strings.Builder
	o.Log = &log
	if err := o.setRun("api", "r1"); err != nil {
		t.Fatal(err)
	}
	if err := o.Restart("api", "web", RestartOptions{}); err != nil {
		t.Fatal(err)
	}
	sup := fakeSup(o)
	if want := []string{"stop api", "start api web,worker"}; !reflect.DeepEqual(sup.calls, want) {
		t.Errorf("supervisor calls = %q, want %q", sup.calls, want)
	}
	if !strings.Contains(log.String(), "Restarting all of api's processes, not only web") || o.currentRun("api") == "r1" {
		t.Errorf("run %s, log:\n%s", o.currentRun("api"), log.String())
	}
}

func TestDeadPaneCommandIsMarked(t *testing.T) {
	if !ClosesOnExit(DeadPaneCommand("shop", "web", "1")) || ClosesOnExit("bin/rails server") {
		t.Error("IsDeadPaneCommand cannot tell the shell from the process")
	}
}

func TestOpenDashboardCreatesSessionAndAttaches(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)

	if err := o.OpenDashboard(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"tmux new-session -d -s neptuno-acme -n neptuno -c " + o.Project.Root + " /bin/neptuno dashboard",
		claudeSplit(o.Project.Root),
		"tmux select-window -t =neptuno-acme:neptuno",
		"attach: tmux attach-session -t =neptuno-acme",
	}
	if !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
}

func TestOpenDashboardAttachesToRunningDashboard(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)
	f.sessions, f.windows[DashboardWindow], f.windows["api"] = true, true, true

	if err := o.OpenDashboard(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"tmux select-window -t =neptuno-acme:neptuno",
		"attach: tmux attach-session -t =neptuno-acme",
	}
	if !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
}

func TestOpenDashboardReopensClosedDashboardInsideTmux(t *testing.T) {
	t.Setenv("TMUX", "/tmp/tmux-0/default,1,0")
	o, f := setup(t)
	f.sessions, f.windows["api"] = true, true

	if err := o.OpenDashboard(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"tmux new-window -d -b -t =neptuno-acme:^ -n neptuno -c " + o.Project.Root + " /bin/neptuno dashboard",
		claudeSplit(o.Project.Root),
		"tmux select-window -t =neptuno-acme:neptuno",
		"tmux switch-client -t =neptuno-acme",
	}
	if !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
}

// claudeSplit is the command that opens Claude Code below the dashboard.
func claudeSplit(root string) string {
	return "tmux split-window -v -d -l 50% -t =neptuno-acme:neptuno -c " + root +
		" " + claudeCommand(nil)
}

func TestOpenDashboardWithoutClaudeSkipsTheSplit(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)
	f.missing = map[string]bool{"claude": true}

	if err := o.OpenDashboard(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"tmux new-session -d -s neptuno-acme -n neptuno -c " + o.Project.Root + " /bin/neptuno dashboard",
		"tmux select-window -t =neptuno-acme:neptuno",
		"attach: tmux attach-session -t =neptuno-acme",
	}
	if !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
}

// hookRunner runs the before_up hook by writing a shared personal env file,
// as a hook that fetches a token would.
type hookRunner struct {
	*fakeRunner
	root string
}

func (h hookRunner) Run(dir, name string, args ...string) error {
	if name == "sh" {
		path := filepath.Join(h.root, "environments/_shared/hook0.local.env")
		if err := os.WriteFile(path, []byte("HOOK0_API_TOKEN=from-hook\n"), 0o600); err != nil {
			return err
		}
	}
	return h.fakeRunner.Run(dir, name, args...)
}

func TestUpResolvesEnvAgainAfterBeforeUpHook(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)
	o.Project.Config.Hooks.BeforeUp = "scripts/before_up.sh"
	o.Runner = hookRunner{f, o.Project.Root}

	if err := o.Up(UpOptions{Selected: []string{"api"}, Detach: true}); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"api", "web"} {
		if got := read(t, filepath.Join(o.Project.Root, ".neptuno/env", repo+".env")); !strings.Contains(got, "HOOK0_API_TOKEN=from-hook\n") {
			t.Errorf("%s.env lacks the value the before_up hook wrote:\n%s", repo, got)
		}
	}
}

func TestUpRebuild(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)
	f.sessions, f.windows["api"] = true, true
	fakeSup(o).running("api", "web", "worker")
	f.containers["api"] = []string{"old", "new"}
	if err := state.Save(o.Project.Root, state.State{LastUp: []string{"web"}}); err != nil {
		t.Fatal(err)
	}

	if err := o.Up(UpOptions{Selected: []string{"api"}, Detach: true, Rebuild: true, NoCache: true}); err != nil {
		t.Fatal(err)
	}
	if want := []string{
		"docker compose build --no-cache api",
		"docker compose up --detach postgres",
		"docker compose up --detach --no-deps --force-recreate api",
	}; !reflect.DeepEqual(f.cmds[:3], want) {
		t.Errorf("commands:\n%s\nwant them to start with:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
	// The recreated container takes the processes with it.
	if want := []string{"stop api", "start api web,worker"}; !reflect.DeepEqual(fakeSup(o).calls, want) {
		t.Errorf("processes were not restarted: %q", fakeSup(o).calls)
	}
	st, err := state.Load(o.Project.Root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.LastUp, []string{"web"}) {
		t.Errorf("LastUp = %v, want the last up's kept", st.LastUp)
	}
}

func TestUpRebuildRefusesWhatItCannotBuild(t *testing.T) {
	o, f := setup(t)
	for name, want := range map[string]string{
		"postgres": "no build section",
		"docs":     "runs on the host",
		"nope":     "unknown service",
	} {
		err := o.Up(UpOptions{Selected: []string{name}, Rebuild: true})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("rebuild %s: err = %v, want %q", name, err, want)
		}
	}
	if len(f.cmds) > 0 {
		t.Errorf("ran commands: %v", f.cmds)
	}
}
