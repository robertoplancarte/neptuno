package cli

import (
	"time"

	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"

	"github.com/mattn/go-isatty"
	"github.com/robertoplancarte/neptuno/internal/env"
	"github.com/robertoplancarte/neptuno/internal/mcp"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/secrets"
	"github.com/robertoplancarte/neptuno/internal/stacks"
	"github.com/robertoplancarte/neptuno/internal/ticket"
	"github.com/robertoplancarte/neptuno/internal/tui"
	"github.com/spf13/cobra"
)

// runDashboard backs `neptuno` with no arguments: inside a project it opens
// the dashboard in the project's tmux or Rex session, attaching to the session or
// switching to it; outside one it prints help, and without a terminal it
// prints a plain table. Without tmux the dashboard runs in this terminal.
func runDashboard(cmd *cobra.Command) error {
	o, err := loadOrchestrator(cmd)
	if errors.Is(err, project.ErrNotFound) {
		fmt.Fprintf(cmd.ErrOrStderr(), "%v\nRun `neptuno init <name>` to create one.\n\n", err)
		return cmd.Help()
	}
	if err != nil {
		return err
	}
	// In a fresh clone, fill in the *.local.env files the project's
	// examples describe before anything starts.
	if firstRun(o.Project) {
		if err := fillSecrets(cmd, o.Project, nil, nil, false); err != nil && !errors.Is(err, secrets.ErrCancelled) {
			return err
		}
	}
	if !isTerminal() {
		fmt.Fprint(cmd.OutOrStdout(), tui.RenderStatus(o.Status()))
		return nil
	}
	if name := o.Mux().Name(); !onPath(name) {
		fmt.Fprintf(cmd.ErrOrStderr(), "%s not found on PATH, so the dashboard runs in this terminal.\n", name)
		return dashboardHere(o, nil)
	}
	if here, err := o.TakeOverTerminal(); err != nil {
		return err
	} else if here {
		return dashboardHere(o, nil)
	}
	return o.OpenDashboard()
}

// newDashboardCommand runs the dashboard in the current terminal. The
// dashboard window of the project's session runs it.
func newDashboardCommand() *cobra.Command {
	return &cobra.Command{
		Use:   orchestrate.DashboardCommand + " [-- claude-args...]",
		Short: "Run the dashboard in this terminal, outside the tmux session",
		Long: "Runs the dashboard right here instead of in the project's tmux session.\n" +
			"`neptuno` with no arguments opens it in the session's neptuno window.\n\n" +
			"It opens on the Project box's Claude tab, running Claude Code in the project\n" +
			"folder. Arguments after -- go to claude.",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 && cmd.ArgsLenAtDash() != 0 {
				return fmt.Errorf("unexpected argument %q; put arguments for claude after --", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			if !isTerminal() {
				rows := o.Status()
				fmt.Fprint(cmd.OutOrStdout(), tui.RenderStatus(rows)+tui.StatusWarnings(rows, o.HostWarnings()))
				return nil
			}
			return dashboardHere(o, args)
		},
	}
}

func isTerminal() bool {
	return isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())
}

// mcpProbeAge is how long the dashboard shows an MCP server's last probe
// before probing it again, unless its service changes state first.
const mcpProbeAge = 30 * time.Second

// dashboardHere runs the dashboard in this terminal, starting Claude Code
// in its Claude tab with claudeArgs.
func dashboardHere(o *orchestrate.Orchestrator, claudeArgs []string) error {
	prober := mcp.NewProber(mcpProbeAge, 800*time.Millisecond)
	live := newLiveOrchestrator(o)
	live.base.MCPProber = prober
	return tui.RunDashboard(tui.DashboardOptions{
		Project:       o.Project.Name,
		Root:          o.Project.Root,
		Session:       o.SessionName(),
		Mux:           o.Mux(),
		Neptuno:       o.Neptuno,
		Status:        func() []orchestrate.ServiceStatus { return live.get().Status() },
		ProbeMCP:      prober.Forget,
		Vars:          func(repo string) ([]env.Var, error) { return live.get().EnvVars(repo) },
		Logs:          func(name string, since time.Time) (string, error) { return live.get().Logs(name, since) },
		MCP:           func() orchestrate.MCPSummary { return live.get().MCPSummary() },
		Volumes:       func() ([]orchestrate.Volume, error) { return live.get().Volumes() },
		InspectVolume: func(v orchestrate.Volume) (orchestrate.VolumeDetail, error) { return live.get().InspectVolume(v) },
		Tickets:       func() ([]orchestrate.TicketInfo, error) { return live.get().Tickets() },
		TicketRepos:   func(t ticket.Ticket) []orchestrate.TicketRepo { return live.get().TicketRepos(t) },
		PlanTicket:    func(name string) (orchestrate.TicketPlan, error) { return live.get().PlanTicket(name) },
		PlanTicketPRs: func(name string) (orchestrate.TicketPRPlan, error) {
			return live.get().PlanTicketPRs(name, orchestrate.TicketPROptions{})
		},
		Stacks:           func() ([]*stacks.Stack, error) { return stacks.List(o.Project.Path("stacks")) },
		HostWarnings:     func() []string { return live.get().HostWarnings() },
		Traces:           func() ([]orchestrate.Trace, error) { return live.get().RecordingTraces() },
		Recordings:       func() ([]orchestrate.Recording, error) { return live.get().Recordings() },
		RecordingsServed: func() bool { return live.get().RecordingsServed() },
		History:          func() ([]orchestrate.Trace, error) { return live.get().History() },
		CommitsBetween:   func(repo, from, to string) ([]string, error) { return live.get().CommitsBetween(repo, from, to) },
		StartClaude:      true,
		ClaudeArgs:       claudeArgs,
		ClaudeSettings:   orchestrate.ClaudeSettings(o.Neptuno, o.Project.Root),
	})
}

// liveOrchestrator hands the dashboard an orchestrator for the project as it
// is on disk now: when neptuno.yml, compose.yml or the repos folder change,
// such as after the dashboard adds a repo, it loads the project again, so
// the lists show the change without restarting neptuno. The dashboard calls
// it from several goroutines at once.
type liveOrchestrator struct {
	mu    sync.Mutex
	base  orchestrate.Orchestrator
	stamp string
}

func newLiveOrchestrator(o *orchestrate.Orchestrator) *liveOrchestrator {
	return &liveOrchestrator{base: *o, stamp: project.Stamp(o.Project.Root)}
}

// get returns a copy of the orchestrator with the current project. A
// project that fails to load, such as a compose.yml saved half-edited,
// keeps the last good one until it loads again.
func (l *liveOrchestrator) get() *orchestrate.Orchestrator {
	l.mu.Lock()
	defer l.mu.Unlock()
	if stamp := project.Stamp(l.base.Project.Root); stamp != l.stamp {
		if p, err := project.Load(l.base.Project.Root); err == nil {
			l.base.Project, l.stamp = p, stamp
		}
	}
	o := l.base
	return &o
}

func newStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Print every repo and service with its state and git commit",
		Long: "Prints what the dashboard shows, once: each repo's state,\n" +
			"processes, branch, commit and commit date, and each service's container\n" +
			"state and ports. Run `neptuno` with no arguments for the interactive dashboard.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			rows := o.Status()
			fmt.Fprint(cmd.OutOrStdout(), tui.RenderStatus(rows)+tui.StatusWarnings(rows, o.HostWarnings()))
			return nil
		},
	}
}

func onPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
