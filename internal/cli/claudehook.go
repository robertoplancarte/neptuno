package cli

import (
	"os"
	"time"

	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/spf13/cobra"
)

// newClaudeHookCommand backs the hooks of the Claude Code the dashboard
// starts, which tell it the repos subagents are working in. Claude Code
// runs it directly, so its parent process is Claude. It prints nothing,
// since Claude Code can add a hook's output to the conversation.
func newClaudeHookCommand() *cobra.Command {
	return &cobra.Command{
		Use:    orchestrate.ClaudeHookCommand + " <project-root>",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return orchestrate.ClaudeHook(args[0], os.Getppid(), cmd.InOrStdin(), time.Now())
		},
	}
}
