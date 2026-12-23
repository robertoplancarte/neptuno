// Package cli wires Neptuno's commands together.
package cli

import (
	"github.com/spf13/cobra"
)

// Version is set at build time with -ldflags "-X github.com/robertoplancarte/neptuno/internal/cli.Version=...".
var Version = "dev"

// NewRootCommand builds the neptuno command tree.
func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "neptuno",
		Short: "Environment as code for multi-repo development",
		Long: "Neptuno runs a multi-repo development environment by driving docker compose\n" +
			"and tmux or Rex. Run it with no arguments inside a project to open the\n" +
			"dashboard, which shows every repo and service, its state and its git\n" +
			"commit, and starts, stops, restarts, rebuilds and opens them. It runs in the first\n" +
			"window of the project's tmux session, which neptuno creates if needed and\n" +
			"attaches to, or switches to when you are already inside tmux.",
		Version:      Version,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			firstRunDoctor(cmd)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDashboard(cmd)
		},
	}
	root.AddCommand(
		newInitCommand(),
		newAddCommand(),
		newStacksCommand(),
		newUpCommand(),
		newDownCommand(),
		newStatusCommand(),
		newDashboardCommand(),
		newClaudeCommand(),
		newExecCommand(),
		newRecordCommand(),
		newRetestCommand(),
		newMCPCommand(),
		newEnvCommand(),
		newTicketCommand(),
		newSecretsCommand(),
		newRestartCommand(),
		newRebuildCommand(),
		newVolumesCommand(),
		newComposeCommand(),
		newHostExecCommand(),
		newContainerExecCommand(),
		newPaneDiedCommand(),
		newClaudeHookCommand(),
		newProcRunCommand(),
		newDoctorCommand(),
	)
	return root
}

// Execute runs the root command with os.Args.
func Execute() error {
	return NewRootCommand().Execute()
}
