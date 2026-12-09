package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/robertoplancarte/neptuno/internal/engine"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/spf13/cobra"
)

func newRecordCommand() *cobra.Command {
	var about string
	cmd := &cobra.Command{
		Use:   "record <recording> [<repo|shared> -- <command...>]",
		Short: "Run browser tests and keep their Playwright traces in a named recording",
		Long: "Runs a repo's browser tests with PLAYWRIGHT_TRACE=all, so passing tests keep\n" +
			"their traces too, and copies the traces the run saved into\n" +
			"tests/recordings/<recording>/<repo>. The dashboard's Traces list shows each\n" +
			"recording as a folder, and enter replays a test in Playwright's Trace\n" +
			"Viewer: every step with its screenshot, the page, console and network.\n\n" +
			"The command runs as neptuno exec <repo> runs it. With shared in place of a\n" +
			"repo, it runs on this machine in tests/, for tests that span repos; give\n" +
			"@playwright/test --trace on there.\n\n" +
			"A recording keeps one run per repo: recording a repo again replaces its\n" +
			"earlier traces there, and other repos' stay. With no command, every run\n" +
			"the recording has is recorded again. tests/recordings/<recording>/recording.json\n" +
			"keeps the runs and --about, which says what the recording shows.\n\n" +
			"Exits with a failed run's status, after keeping its traces.",
		Example: "  neptuno record saved-cards shop -- bin/rails test test/system/checkout_test.rb:12 test/system/cards_test.rb\n" +
			"  neptuno record saved-cards --about \"Paying with a saved card\" api -- bin/rails test test/system/wallet_test.rb\n" +
			"  neptuno record saved-cards shared -- npx playwright test checkout.spec.ts --trace on\n" +
			"  neptuno record saved-cards",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if err := orchestrate.ValidateRecordingName(name); err != nil {
				return err
			}
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			o.Runner = orchestrate.ExecRunner{Out: cmd.ErrOrStderr(), Err: cmd.ErrOrStderr()}
			rec, exists, err := o.LoadRecording(name)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("about") {
				rec.About = about
			}

			var runs []orchestrate.RecordRun
			if len(args) == 1 {
				if !exists || len(rec.Runs) == 0 {
					return fmt.Errorf("there is no recording %s to record again; name a repo and the tests to run, such as: neptuno record %s shop -- bin/rails test test/system/checkout_test.rb", name, name)
				}
				runs = rec.Runs
			} else {
				repo, command := args[1], args[2:]
				if dash := cmd.ArgsLenAtDash(); dash > 2 {
					return fmt.Errorf("put the repo, then --, then the command: neptuno record %s %s -- <command...>", name, repo)
				}
				if repo == "shared" {
					repo = orchestrate.SharedTraces
				}
				if repo != orchestrate.SharedTraces && !o.Project.IsRepo(repo) {
					return fmt.Errorf("no repo named %q; neptuno status lists them, and shared runs tests that span repos in tests/", repo)
				}
				if len(command) == 0 {
					return fmt.Errorf("name the command that runs the tests, such as: neptuno record %s %s -- bin/rails test test/system/checkout_test.rb", name, args[1])
				}
				runs = []orchestrate.RecordRun{{Repo: repo, Command: command}}
			}

			out := cmd.ErrOrStderr()
			var failed error
			for _, run := range runs {
				before := o.SnapshotTraces(run.Repo)
				fmt.Fprintf(out, "Recording %s: %s\n", where(run.Repo), shellJoin(run.Command))
				status, err := runRecorded(o, run)
				if err != nil {
					return err
				}
				n, err := o.CollectTraces(name, run.Repo, before)
				if err != nil {
					return err
				}
				run.RecordedAt, run.Status, run.Traces = time.Now().UTC().Truncate(time.Second), status, n
				rec.SetRun(run)
				folder := filepath.ToSlash(filepath.Join(orchestrate.RecordingFolder(name), run.Repo))
				switch {
				case n == 0:
					fmt.Fprintf(out, "warning: the run saved no traces in %s. Rails repos made with the playwright option save them; other test suites need to write .zip traces there (with @playwright/test, outputDir and --trace on)\n", filepath.ToSlash(orchestrate.TracesFolder(run.Repo)))
				default:
					fmt.Fprintf(out, "Kept %d trace%s in %s\n", n, plural(n), folder)
				}
				if status != 0 && failed == nil {
					failed = exitStatus(status)
				}
			}
			if err := o.SaveRecording(rec); err != nil {
				return err
			}
			fmt.Fprintf(out, "The dashboard's Traces list shows them in %s/; enter replays a test.\n", name)
			if !o.RecordingsServed() {
				fmt.Fprintln(out, "note: compose.yml's playwright service predates recordings, so its Trace Viewer can't open them yet; see the README's Recordings section to update it")
			}
			if failed != nil {
				fmt.Fprintln(out, "Some tests failed; their traces show where.")
				return failed
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&about, "about", "", "what the recording shows, such as the feature being worked on")
	// Flags may come anywhere before --; everything after it is the command.
	return cmd
}

// where names the place a run's command runs, for messages.
func where(repo string) string {
	if repo == orchestrate.SharedTraces {
		return orchestrate.SharedTestsDir + "/"
	}
	return repo
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// exitStatus is a run's non-zero exit status, which neptuno record exits
// with.
type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("the tests exited with status %d", int(e)) }

// runRecorded runs a recording's command, with PLAYWRIGHT_TRACE=all, and
// returns its exit status; tests replace it.
var runRecorded = func(o *orchestrate.Orchestrator, run orchestrate.RecordRun) (int, error) {
	command := run.Command
	if len(command) == 1 {
		command = []string{"sh", "-c", command[0]}
	}
	var c *exec.Cmd
	if run.Repo == orchestrate.SharedTraces {
		c = exec.Command(command[0], command[1:]...)
		c.Dir = o.Project.Path(orchestrate.SharedTestsDir)
		c.Env = append(os.Environ(), "PLAYWRIGHT_TRACE=all")
	} else {
		ec, err := execCommand(o, orchestrate.ExecOptions{
			Service: run.Repo,
			Args:    append([]string{"env", "PLAYWRIGHT_TRACE=all"}, command...),
		})
		if err != nil {
			return 0, err
		}
		argv := engine.Current().Argv(ec.Args)
		c = exec.Command(argv[0], argv[1:]...)
		c.Dir = ec.Dir
	}
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := c.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}
