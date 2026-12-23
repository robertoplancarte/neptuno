package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/robertoplancarte/neptuno/internal/env"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/scaffold"
	"github.com/robertoplancarte/neptuno/internal/secrets"
	"github.com/robertoplancarte/neptuno/internal/state"
	"github.com/robertoplancarte/neptuno/internal/tui"
	"github.com/spf13/cobra"
)

func newUpCommand() *cobra.Command {
	var (
		all, detach, noSecretsPrompt, noDeps bool
		set, without                         []string
	)
	cmd := &cobra.Command{
		Use:   "up [service...]",
		Short: "Pick services and start them with their dependencies",
		Long: "Starts the chosen repos and services plus everything they depend on.\n\n" +
			"With no arguments inside a repo's folder (such as repos/api or\n" +
			"dockerfiles/api), starts that repo. Elsewhere with no arguments, starts\n" +
			"what the active ticket runs (see `neptuno ticket`), or without one shows\n" +
			"a menu of the repos and services in compose.yml.\n" +
			"--without leaves out dependencies you don't need now, such as a backend\n" +
			"that runs elsewhere, and whatever only they need; --no-deps leaves out all\n" +
			"of them. To leave them out whenever a repo uses some env, list what it\n" +
			"needs there in neptuno.yml, as repos.<repo>.envs.<env>.depends_on.\n\n" +
			"Containers start with docker compose. Each repo gets a window in the\n" +
			"project's tmux session with a pane for each line of its Procfile, so one\n" +
			"process exiting leaves the others running, and Neptuno then attaches to it.\n\n" +
			"The proxy starts too when a repo has a site in the Caddyfile, so\n" +
			"http://<repo>.localhost answers; --without proxy leaves it out.\n\n" +
			"First, for every *.local.env.example the started repos and services have\n" +
			"whose *.local.env is missing or lacks keys, it asks for the values in a\n" +
			"terminal, or writes placeholders without one (see `neptuno secrets`).",
		Example: "  neptuno up web                  # web and everything it depends on\n" +
			"  neptuno up web --without api    # all but api and what only api needs\n" +
			"  neptuno up web --no-deps        # web alone, and the proxy",
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			if scaffold.S3UpgradeNeeded(o.Project.Root) {
				fmt.Fprintf(cmd.ErrOrStderr(), "note: this project reaches S3 at %s, so presigned URLs don't open in the browser; run `neptuno init` to move it to %s\n", scaffold.OldS3Endpoint, scaffold.S3Endpoint)
			}
			if scaffold.S3UsersNeeded(o.Project.Root) {
				fmt.Fprintln(cmd.ErrOrStderr(), "note: this project's SeaweedFS has no users, so it lists no buckets (S3 Manager shows none); run `neptuno init` to add them")
			}
			extra, err := env.ParseAssignments(set)
			if err != nil {
				return err
			}

			selected, err := chooseServices(cmd, o, args, all, without, noDeps)
			if errors.Is(err, tui.ErrCancelled) {
				return nil
			}
			if err != nil {
				return err
			}
			if all && len(args) == 0 {
				if without, err = stillNeeded(o.Project, selected, without); err != nil {
					return err
				}
			}
			opts := orchestrate.UpOptions{Selected: selected, Without: without, NoDeps: noDeps, Set: extra, Detach: detach, SecretsChecked: true}
			plan, err := o.Plan(opts)
			if err != nil {
				return err
			}
			if err := fillSecrets(cmd, o.Project, plan.Services, extra, noSecretsPrompt); err != nil {
				if errors.Is(err, secrets.ErrCancelled) {
					return nil
				}
				return err
			}
			return o.Up(opts)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "start every repo and service without showing the menu")
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "do not attach to the tmux session")
	cmd.Flags().StringArrayVar(&set, "set", nil, "set KEY=value for this run, overriding env files, and fill it into *.local.env files that lack it (repeatable)")
	cmd.Flags().StringSliceVar(&without, "without", nil, "dependencies to leave out this time, comma-separated, with whatever only they need")
	cmd.Flags().BoolVar(&noDeps, "no-deps", false, "start only the named services, without their dependencies")
	cmd.Flags().BoolVar(&noSecretsPrompt, "no-secrets-prompt", false, "don't ask for the secrets that *.local.env.example files list; write placeholders for missing keys")
	return cmd
}

// stillNeeded is the part of without that selected, which is everything
// else, still depends on. The rest is left out by not being selected.
func stillNeeded(p *project.Project, selected, without []string) ([]string, error) {
	every, err := p.Closure(selected)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, name := range without {
		if _, ok := p.Services[name]; !ok && !p.IsRepo(name) {
			return nil, fmt.Errorf("unknown service %q", name)
		}
		if slices.Contains(every, name) || name == "proxy" {
			out = append(out, name)
		}
	}
	return out, nil
}

// chooseServices picks what `up` starts: the named services, everything
// with --all but the ones left out, the repo whose folder the user is in, what
// the active ticket runs, or else the menu.
func chooseServices(cmd *cobra.Command, o *orchestrate.Orchestrator, args []string, all bool, without []string, noDeps bool) ([]string, error) {
	p := o.Project
	repos, services := p.Selectable()
	switch {
	case len(args) > 0:
		return args, nil
	case all:
		return slices.DeleteFunc(append(repos, services...), func(name string) bool { return slices.Contains(without, name) }), nil
	}
	if name := serviceFromFolder(cmd, p); name != "" {
		return []string{name}, nil
	}
	if t, err := o.ActiveTicket(); err != nil {
		return nil, err
	} else if t != nil && len(t.Runs()) > 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "Using ticket %s: %s (pass names or --all to choose others)\n", t.Name, strings.Join(t.Runs(), ", "))
		return t.Runs(), nil
	}
	switch {
	case len(repos)+len(services) == 0:
		return nil, errors.New("compose.yml has no services to start")
	case !isatty.IsTerminal(os.Stdin.Fd()) && !isatty.IsCygwinTerminal(os.Stdin.Fd()):
		return nil, errors.New("no terminal for the menu: name the services to start, or pass --all")
	}
	st, err := state.Load(p.Root)
	if err != nil {
		return nil, err
	}
	return tui.PickServices(tui.PickerOptions{
		Title:       fmt.Sprintf("Start which services in %s?", p.Name),
		Repos:       repos,
		Services:    services,
		Preselected: st.LastUp,
		Closure: func(sel []string) ([]string, error) {
			plan, err := o.Plan(orchestrate.UpOptions{Selected: sel, Without: without, NoDeps: noDeps})
			return plan.Starts(), err
		},
	})
}

func newDownCommand() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "down [service...]",
		Short: "Stop the repos' processes and the containers",
		Long: "Stops the named repos' processes and containers. With no arguments inside a\n" +
			"repo's folder (such as repos/api or dockerfiles/api), stops that repo.\n" +
			"Otherwise stops everything, closes the tmux session and runs docker compose down.",
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			if len(args) == 0 && !all {
				if name := serviceFromFolder(cmd, o.Project); name != "" {
					args = []string{name}
				}
			}
			return o.Down(args)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "stop everything, even inside a repo's folder")
	return cmd
}

// serviceFromFolder returns the repo whose folder the working directory is
// in, and says so, so `neptuno up` in dockerfiles/api means `neptuno up api`.
func serviceFromFolder(cmd *cobra.Command, p *project.Project) string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	name := p.ServiceAt(wd)
	if name != "" {
		fmt.Fprintf(cmd.ErrOrStderr(), "Using %s (from the current folder; pass names or --all to choose others)\n", name)
	}
	return name
}

func loadOrchestrator(cmd *cobra.Command) (*orchestrate.Orchestrator, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	p, err := project.Load(wd)
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return &orchestrate.Orchestrator{
		Project: p,
		Runner:  orchestrate.ExecRunner{Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr()},
		Log:     cmd.ErrOrStderr(),
		Neptuno: self,
	}, nil
}

// resetDBWait is how long `neptuno restart --reset-db` waits for the app.
const resetDBWait = 5 * time.Minute

func newRestartCommand() *cobra.Command {
	var wait time.Duration
	var noWait, resetDB bool
	cmd := &cobra.Command{
		Use:   "restart [repo[:process]]",
		Short: "Restart a repo's processes, or one of them, and wait for the app",
		Long: "Restarts the repo's processes in their panes, or only the named one, as\n" +
			"in `neptuno restart api:web`. With no arguments inside a\n" +
			"repo's folder, restarts that repo.\n\n" +
			"It then waits for the processes to run again and for the app to answer\n" +
			"through the proxy, so tests run right after it don't meet 502s: at /up\n" +
			"for a Rails app and / for others, or the path or URL neptuno.yml gives\n" +
			"as repos.<repo>.health (off skips the check). Only a 502, 503 or 504\n" +
			"or no answer counts as not up yet. --wait sets how long it waits, and\n" +
			"--no-wait returns at once.\n\n" +
			"A repo whose window was closed starts again, and an overmind an older\n" +
			"neptuno left running for it is stopped first.\n\n" +
			"--reset-db restarts the repo's container too, with NEPTUNO_RESET_DB=1,\n" +
			"so its entrypoint.sh drops the database, migrates and seeds it. It also\n" +
			"starts a repo that isn't running.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			var target string
			if len(args) == 1 {
				target = args[0]
			} else if target = serviceFromFolder(cmd, o.Project); target == "" {
				return errors.New("name a repo, such as `neptuno restart api` or `neptuno restart api:web`")
			}
			repo, process, _ := strings.Cut(target, ":")
			if noWait {
				wait = 0
			}
			if resetDB {
				if process != "" {
					return errors.New("--reset-db restarts the whole repo; leave out the process")
				}
				// The container runs its setup again before the app boots.
				if !noWait && !cmd.Flags().Changed("wait") {
					wait = resetDBWait
				}
				return o.RestartWithFreshDB(repo, orchestrate.RestartOptions{Wait: wait})
			}
			return o.Restart(repo, process, orchestrate.RestartOptions{Wait: wait})
		},
	}
	cmd.Flags().DurationVar(&wait, "wait", orchestrate.DefaultRestartWait, "how long to wait for the app to answer")
	cmd.Flags().BoolVar(&resetDB, "reset-db", false, "drop, migrate and seed the repo's database; its data is lost")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "return once the processes are started again, without waiting")
	return cmd
}

// newPaneDiedCommand backs the pane-died hook neptuno sets on the
// project's tmux session: it replaces the dead pane of a process that
// exited with a shell on the host, and closes the pane once that shell
// exits. Given the project root, it first saves why the process exited
// when its port or pid file was taken, for `neptuno status` to explain. A
// pane neptuno is stopping itself, held, is left dead for it to restart,
// and a pane that is not a process's is left alone.
func newPaneDiedCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "pane-died <repo> <tmux-socket> <pane> <process> <status> [root] [held]",
		Hidden: true,
		Args:   cobra.RangeArgs(5, 7),
		RunE: func(cmd *cobra.Command, args []string) error {
			repo, socket, pane, process, status := args[0], args[1], args[2], args[3], args[4]
			tmux := func(args ...string) *exec.Cmd {
				return exec.Command("tmux", append([]string{"-S", socket}, args...)...)
			}
			// The shell that replaced the process, or Claude, exited: close
			// its pane. neptuno restart opens a new one.
			start, _ := tmux("display-message", "-p", "-t", pane, "#{pane_start_command}").Output()
			if orchestrate.ClosesOnExit(string(start)) {
				return tmux("kill-pane", "-t", pane).Run()
			}
			// A process that exited at once can die before its pane
			// options are set; its command names it too.
			if r, p, ok := orchestrate.ParseProcMark(string(start)); ok && (repo == "" || process == "") {
				repo, process = r, p
			}
			if repo == "" || process == "" || len(args) == 7 && args[6] != "" {
				return nil
			}
			root := ""
			if len(args) >= 6 {
				root = args[5]
			}
			run := func(args ...string) ([]byte, error) { return tmux(args...).Output() }
			return orchestrate.PaneDied(run, root, repo, pane, process, status)
		},
	}
}

// newProcRunCommand runs one Procfile line in a Rex block: see
// orchestrate.RunProc.
func newProcRunCommand() *cobra.Command {
	var opts orchestrate.ProcRunOptions
	cmd := &cobra.Command{
		Use:    orchestrate.ProcRunCommand + " --root <root> --repo <repo> --name <process> --run <run> -- <command>",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Command = args[0]
			if block := os.Getenv("REX_BLOCK"); block != "" {
				opts.Capture = func() string {
					out, _ := exec.Command("rex", "capture", "-b", block, "--trim").Output()
					return string(out)
				}
			}
			return orchestrate.RunProc(opts)
		},
	}
	cmd.Flags().StringVar(&opts.Root, "root", "", "the project root")
	cmd.Flags().StringVar(&opts.Repo, "repo", "", "the repo")
	cmd.Flags().StringVar(&opts.Name, "name", "", "the process's name in the Procfile")
	cmd.Flags().StringVar(&opts.Run, "run", "", "the run it belongs to")
	return cmd
}
