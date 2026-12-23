package orchestrate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/robertoplancarte/neptuno/internal/engine"
	"github.com/robertoplancarte/neptuno/internal/env"
	"github.com/robertoplancarte/neptuno/internal/mcp"
	"github.com/robertoplancarte/neptuno/internal/procfile"
	"github.com/robertoplancarte/neptuno/internal/procs"
	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/proxy"
	"github.com/robertoplancarte/neptuno/internal/state"
	"github.com/robertoplancarte/neptuno/internal/ticket"
)

// Orchestrator brings a project's services up and down.
type Orchestrator struct {
	Project *project.Project
	Runner  Runner
	// Log receives progress messages and warnings.
	Log io.Writer
	// Neptuno is the path of the neptuno binary, used by host-mode
	// Procfiles.
	Neptuno string
	// MCPProber, when set, is how Status checks the MCP servers: it
	// remembers answers, for a dashboard that asks every few seconds. Nil
	// probes every server on every call, as `neptuno status` does once.
	MCPProber *mcp.Prober
	// Supervisor runs the repos' Procfile processes. Nil uses the
	// multiplexer's.
	Supervisor Supervisor
	// Multiplexer holds the project's session. Nil chooses one; see Mux.
	Multiplexer Multiplexer

	// healthProbe, when set, replaces the GET Restart sends to check that
	// the app is up, for tests.
	healthProbe func(ctx context.Context, url string) (int, error)
}

// UpOptions configures Up.
type UpOptions struct {
	// Selected are the services and repos the user picked.
	Selected []string
	// Without are dependencies of the selection to leave out, along with
	// whatever only they need, and NoDeps leaves out all of them.
	Without []string
	NoDeps  bool
	// Set holds --set KEY=value overrides for every repo.
	Set map[string]string
	// ResetDB are repos whose containers start this time with
	// NEPTUNO_RESET_DB=1, from a fresh database.
	ResetDB []string
	// Detach skips attaching to the tmux session.
	Detach bool
	// Rebuild builds the selected services' images again before starting
	// them, and recreates their containers from the new images, as after
	// a change to a Dockerfile. Their dependencies start as usual.
	Rebuild bool
	// NoCache builds without the build cache, with Rebuild.
	NoCache bool
	// Pull pulls newer base images while building, with Rebuild.
	Pull bool
	// SecretsChecked says the caller already filled in the started repos'
	// *.local.env files from their examples, asking in a terminal. Without
	// it, Up writes placeholders for missing keys itself, without asking.
	SecretsChecked bool
}

// Plan is what Up will start.
type Plan struct {
	// Services is the selection plus its dependencies, dependencies first.
	Services []string
	// Compose are the services started with docker compose.
	Compose []string
	// Repos are the repos whose processes get a window.
	Repos []string
	// Skipped are the services compose.yml says the selection depends on
	// that Up leaves out, because of the options or a repo's env.
	Skipped []string
	// Proxy says Up also starts the reverse proxy, which nothing depends
	// on, because a repo in the plan answers through it.
	Proxy bool
}

// Starts lists everything Up starts.
func (p Plan) Starts() []string {
	if p.Proxy {
		return append(slices.Clone(p.Services), proxyService)
	}
	return p.Services
}

// SessionName is the project's session in the multiplexer.
func (o *Orchestrator) SessionName() string {
	return "neptuno-" + strings.NewReplacer(".", "-", ":", "-").Replace(o.Project.Name)
}

// closure is the selection plus the dependencies Up starts with it, given
// the env each repo uses.
func (o *Orchestrator) closure(opts UpOptions) ([]string, error) {
	p := o.Project
	st, err := state.Load(p.Root)
	if err != nil {
		return nil, err
	}
	return p.ClosureWith(opts.Selected, project.ClosureOptions{
		Env:     func(repo string) string { return st.EnvFor(repo, p.Config.DefaultEnv) },
		Without: opts.Without,
		NoDeps:  opts.NoDeps,
	})
}

// Plan resolves the selection's dependencies.
func (o *Orchestrator) Plan(opts UpOptions) (Plan, error) {
	p := o.Project
	every, err := p.Closure(opts.Selected)
	if err != nil {
		return Plan{}, err
	}
	if opts.Without, err = o.ticketWithout(opts, every); err != nil {
		return Plan{}, err
	}
	for _, name := range opts.Without {
		switch {
		case slices.Contains(opts.Selected, name):
			return Plan{}, fmt.Errorf("%s is both named to start and left out", name)
		case name == proxyService && p.Services[name].Name != "":
			// Nothing depends on it, but up starts it for the repos.
		case !slices.Contains(every, name):
			return Plan{}, fmt.Errorf("can't leave out %s: %s doesn't depend on it", name, strings.Join(opts.Selected, ", "))
		}
	}
	all, err := o.closure(opts)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{Services: all}
	for _, name := range every {
		if !slices.Contains(all, name) {
			plan.Skipped = append(plan.Skipped, name)
		}
	}
	for _, name := range all {
		if p.IsRepo(name) && p.RunMode(name) == project.RunHost {
			plan.Repos = append(plan.Repos, name)
			continue
		}
		plan.Compose = append(plan.Compose, name)
		if p.IsRepo(name) {
			plan.Repos = append(plan.Repos, name)
		}
	}
	plan.Proxy = o.needsProxy(plan.Repos) && !slices.Contains(all, proxyService) && !slices.Contains(opts.Without, proxyService)
	return plan, nil
}

// Up writes env files and Procfiles, starts the containers, runs each
// repo's processes in a window of the project's tmux session, and attaches
// to it.
func (o *Orchestrator) Up(opts UpOptions) error {
	p := o.Project
	if len(opts.Selected) == 0 {
		return errors.New("nothing selected")
	}
	plan, err := o.Plan(opts)
	if err != nil {
		return err
	}
	var rebuild []string
	if opts.Rebuild {
		if rebuild, err = o.rebuildTargets(opts.Selected); err != nil {
			return err
		}
	}

	if !opts.SecretsChecked {
		if err := o.fillSecrets(plan.Services, opts.Set); err != nil {
			return err
		}
	}

	st, err := state.Load(p.Root)
	if err != nil {
		return err
	}

	// compose.yml can point any repo's env_file at .neptuno/env, so write
	// them all: docker compose refuses to load a project with one missing.
	if err := o.writeEnvFiles(st, opts.Set, opts.ResetDB); err != nil {
		return err
	}

	var windows []string
	for _, repo := range plan.Repos {
		o.warnIfEmpty(repo)
		o.warnNoInit(repo)
		ok, err := o.writeProcfile(repo)
		if err != nil {
			return err
		}
		if ok {
			windows = append(windows, repo)
		}
	}

	// The playwright service mounts tests/, which git ignores, so a fresh
	// clone lacks it.
	if slices.Contains(plan.Services, PlaywrightService) {
		if err := o.prepareSharedTests(); err != nil {
			return err
		}
	}

	if err := o.checkTools(len(plan.Compose) > 0, len(windows) > 0); err != nil {
		return err
	}
	if err := o.hook("before_up", p.Config.Hooks.BeforeUp); err != nil {
		return err
	}
	// The hook may write env files, such as a token in
	// environments/_shared/*.local.env, so resolve them again.
	if p.Config.Hooks.BeforeUp != "" {
		if err := o.writeEnvFiles(st, opts.Set, opts.ResetDB); err != nil {
			return err
		}
	}

	if len(rebuild) > 0 {
		fmt.Fprintf(o.Log, "Rebuilding images: %s\n", strings.Join(rebuild, ", "))
		if err := o.composeBuild(rebuild, opts.NoCache, opts.Pull); err != nil {
			return err
		}
	}

	// compose starts what depends_on lists unless told not to. With
	// --no-deps it still starts the named services in order, waiting for
	// the health checks between them.
	var flags []string
	if len(plan.Skipped) > 0 {
		flags = append(flags, "--no-deps")
		o.noteSkipped(plan.Skipped)
	}

	before := o.containerIDs(windows)
	// The rebuilt services start last, recreated from their new images
	// even where compose would keep the old container, as podman-compose
	// does; their dependencies start first, as usual.
	rest := slices.DeleteFunc(slices.Clone(plan.Compose), func(name string) bool { return slices.Contains(rebuild, name) })
	if len(rest) > 0 {
		fmt.Fprintf(o.Log, "Starting containers: %s\n", strings.Join(rest, ", "))
		if err := o.composeUp(rest, flags...); err != nil {
			return err
		}
	}
	if len(rebuild) > 0 {
		fmt.Fprintf(o.Log, "Recreating containers: %s\n", strings.Join(rebuild, ", "))
		if err := o.composeUp(rebuild, "--no-deps", "--force-recreate"); err != nil {
			return err
		}
	}
	if plan.Proxy {
		// On its own and without its dependencies, so a port that is
		// taken doesn't keep the repos from starting.
		if err := o.composeUp([]string{proxyService}, "--no-deps"); err != nil {
			fmt.Fprintf(o.Log, "warning: the proxy didn't start, so http://<repo>.localhost won't answer; free the port it needs, or change its ports in compose.yml, and run `neptuno up -d proxy`: %v\n", err)
		}
	}
	after := o.containerIDs(windows)

	if len(windows) > 0 {
		if err := o.ensureDashboard(); err != nil {
			return err
		}
	}
	for _, repo := range windows {
		// A recreated container (new env or image) takes the old exec'd
		// processes with it, so they have to start over.
		recreated := before[repo] != "" && before[repo] != after[repo]
		if err := o.openWindow(repo, recreated); err != nil {
			return err
		}
	}

	if err := o.hook("after_up", p.Config.Hooks.AfterUp); err != nil {
		return err
	}

	// A rebuild of one service isn't a choice of what to run, so the
	// menu keeps offering the last up's.
	if !opts.Rebuild {
		st.LastUp = opts.Selected
	}
	if err := state.Save(p.Root, st); err != nil {
		return err
	}
	// After the save above, which would otherwise undo what SyncMCP
	// records in the state file.
	if _, err := o.SyncMCP(); err != nil {
		fmt.Fprintf(o.Log, "warning: could not write the MCP configs: %v\n", err)
	}
	o.remindSecrets(plan.Services)

	if len(windows) == 0 || opts.Detach {
		if len(windows) > 0 {
			fmt.Fprintln(o.Log, o.Mux().AttachHint())
		}
		return nil
	}
	return o.attach()
}

// needsProxy reports whether the project's reverse proxy serves any of
// repos: compose.yml has it, and the Caddyfile a site for the repo.
func (o *Orchestrator) needsProxy(repos []string) bool {
	if _, ok := o.Project.Services[proxyService]; !ok {
		return false
	}
	sites, _ := o.proxySites(nil)
	return slices.ContainsFunc(repos, func(repo string) bool { return len(proxy.URLs(sites, repo, nil)) > 0 })
}

// noteSkipped says which dependencies aren't started, and which of them
// still run from before, since up never stops anything.
func (o *Orchestrator) noteSkipped(skipped []string) {
	fmt.Fprintf(o.Log, "Leaving out dependencies: %s\n", strings.Join(skipped, ", "))
	out, err := o.Runner.Output(o.Project.Root, "docker", "compose", "ps", "--services", "--status", "running")
	if err != nil {
		return
	}
	up := strings.Fields(out)
	still := slices.DeleteFunc(slices.Clone(skipped), func(name string) bool { return !slices.Contains(up, name) })
	if len(still) > 0 {
		fmt.Fprintf(o.Log, "note: still running from before: %s; if nothing else needs them, stop them with `neptuno down %s`\n",
			strings.Join(still, ", "), strings.Join(still, " "))
	}
}

// rebuildTargets checks that every selected name has an image compose
// builds, and returns them.
func (o *Orchestrator) rebuildTargets(selected []string) ([]string, error) {
	p := o.Project
	for _, name := range selected {
		_, inCompose := p.Services[name]
		switch {
		case p.IsRepo(name) && p.RunMode(name) == project.RunHost:
			return nil, fmt.Errorf("%s runs on the host, so it has no image to rebuild; restart it with `neptuno restart %s`", name, name)
		case !inCompose && !p.IsRepo(name):
			return nil, fmt.Errorf("unknown service %q", name)
		case !p.Buildable(name):
			return nil, fmt.Errorf("compose.yml gives %s no build section, so its image is pulled, not built", name)
		}
	}
	return selected, nil
}

// WriteEnvFiles resolves every repo's env into .neptuno/env/<repo>.env.
func (o *Orchestrator) WriteEnvFiles(st state.State, set map[string]string) error {
	return o.writeEnvFiles(st, set, nil)
}

// writeEnvFiles is WriteEnvFiles, telling the repos in reset to start from
// a fresh database.
func (o *Orchestrator) writeEnvFiles(st state.State, set map[string]string, reset []string) error {
	p := o.Project
	resolver := ticket.Resolver(p, st)
	for _, repo := range p.Repos {
		set := set
		if slices.Contains(reset, repo) {
			set = maps.Clone(set)
			if set == nil {
				set = map[string]string{}
			}
			set[ticket.ResetEnv] = "1"
		}
		vars, err := resolver.Resolve(repo, st.EnvFor(repo, p.Config.DefaultEnv), set)
		if err != nil {
			return err
		}
		if err := env.Write(EnvFile(p, repo), vars); err != nil {
			return err
		}
	}
	return nil
}

// EnvFile is where a repo's resolved env is written.
func EnvFile(p *project.Project, repo string) string {
	return p.Path(".neptuno", "env", repo+".env")
}

func (o *Orchestrator) generatedProcfile(repo string) string {
	return o.Project.Path(".neptuno", "procfiles", repo, "Procfile")
}

// writeProcfile wraps procfiles/<repo>/Procfile. It reports false when the
// repo has no Procfile, so it runs as a container only.
func (o *Orchestrator) writeProcfile(repo string) (bool, error) {
	p := o.Project
	entries, err := procfile.ParseFile(p.Path("procfiles", repo, "Procfile"))
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(o.Log, "warning: procfiles/%s/Procfile is missing, so %s runs as a container only\n", repo, repo)
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if len(entries) == 0 {
		fmt.Fprintf(o.Log, "warning: procfiles/%s/Procfile has no processes\n", repo)
		return false, nil
	}
	if p.RunMode(repo) == project.RunHost {
		entries = procfile.WrapHost(entries, o.Neptuno, repo)
	} else {
		_, err := os.Stat(p.Path("dockerfiles", repo, "entrypoint.sh"))
		entries = procfile.WrapContainer(entries, o.Neptuno, repo, err == nil)
	}
	return true, procfile.Write(o.generatedProcfile(repo), entries)
}

// warnNoInit warns when a container-mode repo's service has no init: true.
// Its PID 1, such as `sleep infinity`, then never reaps the processes that
// exit, and they stay in the container as zombies.
func (o *Orchestrator) warnNoInit(repo string) {
	p := o.Project
	svc, ok := p.Services[repo]
	if !ok || svc.Init || p.RunMode(repo) != project.RunContainer {
		return
	}
	fmt.Fprintf(o.Log, "warning: compose.yml doesn't set init: true for %s, so processes that exit stay in its container as zombies; add `init: true` to its service and run `neptuno up %s` again\n", repo, repo)
}

func (o *Orchestrator) warnIfEmpty(repo string) {
	entries, err := os.ReadDir(o.Project.Path("repos", repo))
	if err == nil && len(entries) == 0 {
		fmt.Fprintf(o.Log, "warning: repos/%s is empty; run `git submodule update --init`\n", repo)
	}
}

// missingEngine names what to install when the container engine is missing.
func missingEngine() string {
	if e := engine.Current(); e.IsPodman() || len(e.Programs()) > 1 {
		return strings.Join(e.Programs(), " and ")
	}
	return "docker (or podman)"
}

func (o *Orchestrator) checkTools(docker, processes bool) error {
	var need []string
	if docker {
		need = append(need, engine.Docker)
	}
	if processes {
		need = append(need, o.Mux().Name())
	}
	var missing []string
	for _, tool := range need {
		if o.Runner.LookPath(tool) != nil {
			if tool == engine.Docker {
				// The runner looks for the engine's programs, such as podman.
				tool = missingEngine()
			}
			missing = append(missing, tool)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s not found on PATH", strings.Join(missing, ", "))
	}
	return nil
}

func (o *Orchestrator) hook(name, script string) error {
	if script == "" {
		return nil
	}
	fmt.Fprintf(o.Log, "Running %s hook: %s\n", name, script)
	if err := o.Runner.Run(o.Project.Root, "sh", "-c", script); err != nil {
		return fmt.Errorf("%s hook: %w", name, err)
	}
	return nil
}

func (o *Orchestrator) hasSession() bool {
	return o.Mux().HasSession()
}

func (o *Orchestrator) target(repo string) string {
	return "=" + o.SessionName() + ":" + repo
}

func (o *Orchestrator) hasWindow(repo string) bool {
	return o.Mux().HasWindow(repo)
}

// openWindow makes sure the repo's processes run in its window of the
// project's session, each in a pane of its own, so one exiting leaves the
// others running. With restart, or when the window is missing, it stops
// whatever runs and starts every process again under a new run.
func (o *Orchestrator) openWindow(repo string, restart bool) error {
	o.stopLegacyOvermind(repo)
	sup := o.supervisor()
	if _, running := sup.Processes(repo); running && !restart {
		o.sweep(repo, o.currentRun(repo))
		fmt.Fprintf(o.Log, "%s is already running in window %s of %s\n", repo, repo, o.SessionName())
		return nil
	}
	entries, err := procfile.ParseFile(o.generatedProcfile(repo))
	if err != nil {
		return err
	}
	// Replace processes whose container was recreated, and a window
	// that outlived them.
	if err := sup.Stop(repo); err != nil {
		return err
	}
	run := procs.NewRunID()
	if err := o.setRun(repo, run); err != nil {
		return err
	}
	o.sweep(repo, run)
	fmt.Fprintf(o.Log, "Starting %s's processes\n", repo)
	return sup.Start(repo, run, entries)
}

// OpenDashboard shows the dashboard in the project's session. It creates
// the session when there is none, and puts the dashboard window back when
// it was closed, then selects that window and attaches to the session, or
// switches to it when already inside the multiplexer.
func (o *Orchestrator) OpenDashboard() error {
	mux := o.Mux()
	if o.Runner.LookPath(mux.Name()) != nil {
		return fmt.Errorf("%s not found on PATH", mux.Name())
	}
	if err := o.ensureDashboard(); err != nil {
		return err
	}
	_ = mux.Select(DashboardWindow, "")
	return o.attach()
}

// TakeOverTerminal reports whether the dashboard should run in this
// terminal, as the dashboard window of the project's session: in Rex, the
// tab neptuno was started from becomes the dashboard window, unless the
// project has a dashboard window elsewhere.
func (o *Orchestrator) TakeOverTerminal() (bool, error) {
	t, ok := o.Mux().(interface{ TakeOverTerminal() (bool, error) })
	if !ok || o.Runner.LookPath(o.Mux().Name()) != nil {
		return false, nil
	}
	here, err := t.TakeOverTerminal()
	if err != nil || !here {
		return false, err
	}
	return true, nil
}

// DashboardCommand is the neptuno subcommand that runs the dashboard in the
// terminal it is given. The dashboard window runs it, since bare neptuno
// would open the session again.
const DashboardCommand = "dashboard"

// ensureDashboard makes sure the project's session exists and its first
// window, named neptuno, runs the dashboard, which runs Claude Code in its
// Claude tab. A dashboard closed with q comes back before the first window,
// next to the others.
func (o *Orchestrator) ensureDashboard() error {
	return o.ensureDashboardWith(nil)
}

// ensureDashboardWith is ensureDashboard, passing claudeArgs to the Claude
// Code the dashboard starts when it opens the window. The dashboard runs
// Claude in the project root, so it reads the project's .mcp.json,
// AGENTS.md, CLAUDE.md, .claude/settings.json and the repos' subagents in
// .claude/agents.
func (o *Orchestrator) ensureDashboardWith(claudeArgs []string) error {
	if o.hasWindow(DashboardWindow) {
		return nil
	}
	return o.Mux().NewDashboardWindow(o.dashboardCommand(claudeArgs))
}

// runFile holds the ID of the repo's current run, relative to the project
// root: a fresh one each time neptuno starts all of the repo's processes.
func runFile(repo string) string {
	return filepath.Join(".neptuno", "run", repo+".run")
}

// currentRun is the ID of the repo's current run, or "" when it has none,
// as after neptuno down.
func (o *Orchestrator) currentRun(repo string) string {
	b, err := os.ReadFile(o.Project.Path(runFile(repo)))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// sweep stops the processes in a container-mode repo's container that any
// run but run started, such as those of processes that were killed or
// replaced without stopping them. It does nothing when run is
// unknown or the container is not running.
func (o *Orchestrator) sweep(repo, run string) {
	p := o.Project
	if run == "" || p.RunMode(repo) != project.RunContainer {
		return
	}
	out, err := o.Runner.Output(p.Root, "docker", "compose", "exec", "-T", "-e", procs.RunEnv+"="+run, repo, "sh", "-c", procs.SweepScript)
	if err != nil {
		return
	}
	if names := procs.ParseSweep(out); len(names) > 0 {
		fmt.Fprintf(o.Log, "Stopped %s in %s's container, left running by an earlier run\n", strings.Join(names, ", "), repo)
	}
}

// setRun records run as the repo's current run.
func (o *Orchestrator) setRun(repo, run string) error {
	path := o.Project.Path(runFile(repo))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(run+"\n"), 0o644)
}

// deadPaneMark starts DeadPaneCommand, so the pane-died hook can tell the
// shell from the process it replaced.
const deadPaneMark = ": neptuno-shell; "

// claudeMark started the command of the Claude Code pane that older
// neptunos opened below the dashboard. A session they started may still
// have one.
const claudeMark = ": neptuno-claude; "

// ClosesOnExit reports whether the pane-died hook closes a pane with this
// start command, as tmux shows it, instead of leaving a shell: the shell
// DeadPaneCommand left, or Claude's tab.
func ClosesOnExit(command string) bool {
	return strings.Contains(command, strings.TrimSpace(deadPaneMark)) ||
		strings.Contains(command, strings.TrimSpace(claudeMark))
}

// DeadPaneCommand is what the window of a process that exited runs instead:
// a note on how to rerun it, then the user's shell, in the project root.
func DeadPaneCommand(repo, process, status string, notes ...string) string {
	exited := "exited"
	if status != "" {
		exited += " with status " + status
	}
	msg := fmt.Sprintf("%s %s. Run it again with: neptuno restart %s:%s", process, exited, repo, process)
	echo := ""
	for _, n := range notes {
		echo += "echo " + procfile.Quote(n) + "; "
	}
	return deadPaneMark + fmt.Sprintf(`echo; %secho %s; echo; exec "${SHELL:-/bin/sh}"`, echo, procfile.Quote(msg))
}

// containerIDs maps container-mode repos to their running container, if any.
func (o *Orchestrator) containerIDs(repos []string) map[string]string {
	ids := map[string]string{}
	for _, repo := range repos {
		if o.Project.RunMode(repo) == project.RunContainer {
			ids[repo], _ = o.Runner.Output(o.Project.Root, "docker", "compose", "ps", "--quiet", repo)
		}
	}
	return ids
}

func (o *Orchestrator) attach() error {
	return o.Mux().Attach()
}

// Down stops the repos' processes and the containers. With no names it
// stops everything and closes the tmux session.
func (o *Orchestrator) Down(names []string) error {
	p := o.Project
	if err := o.hook("before_down", p.Config.Hooks.BeforeDown); err != nil {
		return err
	}

	daemons := o.hostOverminds()
	repos := names
	if len(names) == 0 {
		repos = append([]string(nil), p.Repos...)
		for _, d := range daemons {
			if !slices.Contains(repos, d.Repo) {
				repos = append(repos, d.Repo)
			}
		}
	}
	for _, name := range names {
		if _, ok := p.Services[name]; !ok && !p.IsRepo(name) && countFor(daemons, name) == 0 {
			return fmt.Errorf("unknown service %q", name)
		}
	}

	sup := o.supervisor()
	for _, repo := range repos {
		if countFor(daemons, repo) > 0 || o.legacyFiles(repo) {
			o.stopLegacyOvermind(repo)
		}
		if !p.IsRepo(repo) {
			continue
		}
		if _, running := sup.Processes(repo); running || o.hasWindow(repo) {
			fmt.Fprintf(o.Log, "Stopping %s's processes\n", repo)
			if err := sup.Stop(repo); err != nil {
				fmt.Fprintf(o.Log, "warning: could not stop %s's processes: %v\n", repo, err)
			}
		}
		_ = os.Remove(p.Path(runFile(repo)))
	}

	if len(names) == 0 {
		if o.hasSession() {
			_ = o.Mux().KillSession()
		}
		fmt.Fprintln(o.Log, "Stopping containers")
		// --remove-orphans also clears containers of services since
		// removed from compose.yml, which would otherwise keep the
		// project network in use and make down fail.
		return o.Runner.Run(p.Root, "docker", "compose", "down", "--remove-orphans")
	}

	var compose []string
	for _, name := range names {
		if _, ok := p.Services[name]; ok {
			compose = append(compose, name)
		}
	}
	if len(compose) == 0 {
		return nil
	}
	fmt.Fprintf(o.Log, "Stopping containers: %s\n", strings.Join(compose, ", "))
	return o.Runner.Run(p.Root, "docker", append([]string{"compose", "stop"}, compose...)...)
}
