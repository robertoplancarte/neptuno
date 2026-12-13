package orchestrate

import (
	"errors"
	"fmt"

	"github.com/robertoplancarte/neptuno/internal/procfile"
)

// ClaudeOptions configures Claude.
type ClaudeOptions struct {
	// Args are passed to claude when the dashboard starts it, such as
	// --continue. A dashboard that already runs keeps its session.
	Args []string
	// Detach selects the dashboard without attaching to the session.
	Detach bool
}

// Claude shows the project's Claude Code session, which the dashboard runs
// in its Project box's Claude tab, on the host in the project folder. It
// opens the dashboard window when it is missing, selects it, and attaches
// to the session, or switches to it inside tmux. A dashboard opens on its
// Claude tab.
//
// Claude edits code in repos/ directly and runs the repos' own tools in
// their containers with neptuno exec, so nothing about Claude lives in the
// containers.
func (o *Orchestrator) Claude(opts ClaudeOptions) error {
	mux := o.Mux()
	if o.Runner.LookPath(mux.Name()) != nil {
		return fmt.Errorf("%s not found on PATH", mux.Name())
	}
	if o.Runner.LookPath("claude") != nil {
		return errors.New("claude not found on PATH; install Claude Code from https://claude.com/claude-code")
	}
	if _, err := o.SyncMCP(); err != nil {
		fmt.Fprintf(o.Log, "warning: could not write the MCP configs: %v\n", err)
	}
	if o.hasWindow(DashboardWindow) {
		if len(opts.Args) > 0 {
			fmt.Fprintln(o.Log, "The dashboard already runs Claude Code, so the arguments for claude were not used.")
		}
	} else if err := o.ensureDashboardWith(opts.Args); err != nil {
		return err
	}
	_ = mux.Select(DashboardWindow, "")
	if opts.Detach {
		return nil
	}
	return o.attach()
}

// dashboardCommand runs the dashboard, which starts Claude Code with
// claudeArgs in its Claude tab.
func (o *Orchestrator) dashboardCommand(claudeArgs []string) string {
	command := procfile.Quote(o.Neptuno) + " " + DashboardCommand
	if len(claudeArgs) > 0 {
		command += " --"
		for _, a := range claudeArgs {
			command += " " + procfile.Quote(a)
		}
	}
	return command
}
