package cli

import (
	"fmt"

	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/spf13/cobra"
)

func newClaudeCommand() *cobra.Command {
	var detach bool
	cmd := &cobra.Command{
		Use:   "claude [-- claude-args...]",
		Short: "Open the project's Claude Code, in the dashboard",
		Long: "Shows the dashboard, in the first window of the project's tmux or Rex session,\n" +
			"opening it if it is missing. The dashboard runs Claude Code in its Project\n" +
			"box's Claude tab, which it opens on; c in the dashboard goes back to it.\n" +
			"Claude runs on this machine in the project folder: it edits the\n" +
			"code in repos/ directly, runs each repo's tools in its container with\n" +
			"`neptuno exec <repo> -- <command>`, and has a subagent per repo in\n" +
			".claude/agents for work inside one repo. .mcp.json gives it the repos' MCP\n" +
			"servers, and .claude/settings.json lets it edit repos/ and run neptuno exec\n" +
			"without asking.\n\n" +
			"Arguments after -- go to claude when the dashboard starts it.",
		Example: "  neptuno claude\n" +
			"  neptuno claude -- --continue",
		RunE: func(cmd *cobra.Command, args []string) error {
			var claudeArgs []string
			if dash := cmd.ArgsLenAtDash(); dash >= 0 {
				args, claudeArgs = args[:dash], args[dash:]
			}
			if len(args) > 0 {
				return fmt.Errorf("Claude Code now runs on this machine for the whole project, not in a repo's container. "+
					"Run `neptuno claude` and ask it to work on %s: it hands the task to %s's subagent, which runs commands with `neptuno exec %s`", args[0], args[0], args[0])
			}
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			return o.Claude(orchestrate.ClaudeOptions{Args: claudeArgs, Detach: detach})
		},
	}
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "select the dashboard without attaching to the session")
	cmd.AddCommand(&cobra.Command{
		Use:   "sync",
		Short: "Bring the repos' subagents and slash commands up to date",
		Long: "Writes a subagent per repo in .claude/agents, listing the skills and agents\n" +
			"the repo ships in repos/<repo>/.claude, and a wrapper per command the repo\n" +
			"ships in repos/<repo>/.claude/commands, as .claude/commands/<repo>-<cmd>.md,\n" +
			"which hands the command to the repo's subagent. Removes wrappers whose\n" +
			"command is gone. Files you edited are left alone.\n\n" +
			"`neptuno up`, `neptuno add` and `neptuno mcp sync` do the same. Run this after\n" +
			"a repo adds or removes commands, such as after `bin/rails hyperdrive:sync`\n" +
			"or `bundle install`, without restarting anything.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			changed, err := o.SyncClaude()
			if err == nil && !changed {
				fmt.Fprintln(cmd.ErrOrStderr(), "The repos' subagents and commands are up to date.")
			}
			return err
		},
	})
	return cmd
}
