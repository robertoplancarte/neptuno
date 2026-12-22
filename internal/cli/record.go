package cli

import (
	"errors"
	"fmt"
	"io"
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
		Use:   "record <recording> [<test file[:line]>...]",
		Short: "Run integration tests and keep their Playwright traces in a named recording",
		Long: "Runs Playwright integration tests in tests/, the project's tests that drive\n" +
			"its apps together, and keeps every test's trace, passing or not, in\n" +
			"tests/recordings/<recording>. The dashboard's Project Integration Tests\n" +
			"list shows each recording as a folder, and enter replays a test in\n" +
			"Playwright's Trace Viewer: every step with its screenshot, the page,\n" +
			"console and network.\n\n" +
			"The tests run with npx playwright test in the playwright service, in\n" +
			"tests/, which installs tests/package.json the first time, with --trace on\n" +
			"and a reporter that saves each test's name, result, location and tags.\n" +
			"Every test's trace also goes to its history in tests/history, with the\n" +
			"commit the project is at, which the dashboard shows.\n\n" +
			"Recording again replaces the recording's tests and traces. With no tests,\n" +
			"the same tests are recorded again. tests/recordings/<recording>/recording.json\n" +
			"keeps them and --about, which says what the recording shows.\n\n" +
			"Exits with the tests' status, after keeping their traces.",
		Example: "  neptuno record saved-cards --about \"Paying with a saved card\" checkout.spec.ts:12 cards.spec.ts\n" +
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

			runs := rec.Runs
			if len(args) == 1 {
				if !exists || len(rec.Runs) == 0 {
					return fmt.Errorf("there is no recording %s to record again; name the tests in tests/ to record, such as: neptuno record %s checkout.spec.ts:12", name, name)
				}
			} else {
				runs = []orchestrate.RecordRun{{Repo: orchestrate.SharedTraces, Command: orchestrate.RetestCommand(orchestrate.SharedTraces, args[1:])}}
				// A recording holds one set of tests: drop an earlier run's.
				rec.Runs = nil
				if err := o.ClearRecording(name); err != nil {
					return err
				}
			}

			out := cmd.ErrOrStderr()
			var failed error
			for _, run := range runs {
				fmt.Fprintf(out, "Recording %s: %s\n", where(run.Repo), shellJoin(run.Command))
				traces, status, err := runAndKeep(o, out, run.Repo, run.Command)
				if err != nil {
					return err
				}
				if err := o.CollectTraces(name, run.Repo, traces); err != nil {
					return err
				}
				n := len(traces)
				run.RecordedAt, run.Status, run.Traces = time.Now().UTC().Truncate(time.Second), status, n
				rec.SetRun(run)
				folder := filepath.ToSlash(filepath.Join(orchestrate.RecordingFolder(name), run.Repo))
				if n > 0 {
					fmt.Fprintf(out, "Kept %d trace%s in %s\n", n, plural(n), folder)
				}
				if status != 0 && failed == nil {
					failed = exitStatus(status)
				}
			}
			if err := o.SaveRecording(rec); err != nil {
				return err
			}
			fmt.Fprintf(out, "The dashboard's Project Integration Tests list shows them in %s/; enter replays a test.\n", name)
			if failed != nil {
				fmt.Fprintln(out, "Some tests failed; their traces show where.")
				return failed
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&about, "about", "", "what the recording shows, such as the feature being worked on")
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

// runAndKeep runs a command of repo's tests with PLAYWRIGHT_TRACE=all,
// adds the traces it saved to their tests' history, and returns them with
// the command's exit status.
func runAndKeep(o *orchestrate.Orchestrator, out io.Writer, repo string, command []string) ([]orchestrate.Trace, int, error) {
	if repo == orchestrate.SharedTraces && !o.RecordingsServed() {
		return nil, 0, errors.New("compose.yml's playwright service predates running the integration tests in tests/ in it; see docs/testing.md in Neptuno's repo to update it")
	}
	before := o.SnapshotTraces(repo)
	status, err := runRecorded(o, orchestrate.RecordRun{Repo: repo, Command: command})
	if err != nil {
		return nil, status, err
	}
	traces, err := o.NewTraces(repo, before)
	if err != nil {
		return traces, status, err
	}
	if len(traces) == 0 {
		fmt.Fprintf(out, "warning: the run saved no traces in %s. Rails repos made with the playwright option save them; other test suites need to write .zip traces there\n", filepath.ToSlash(orchestrate.TracesFolder(repo)))
	}
	if err := o.ArchiveTraces(repo, traces); err != nil {
		fmt.Fprintln(out, "warning: could not add the traces to their history: "+err.Error())
	}
	return traces, status, nil
}

// runRecorded runs a command of a repo's tests, with PLAYWRIGHT_TRACE=all,
// where neptuno exec runs it, or, for the tests that span repos, in the
// playwright service, and returns its exit status; tests replace it.
var runRecorded = func(o *orchestrate.Orchestrator, run orchestrate.RecordRun) (int, error) {
	service, command := run.Repo, run.Command
	if run.Repo == orchestrate.SharedTraces {
		c, err := o.SharedRun(command)
		if err != nil {
			return 0, err
		}
		service, command = orchestrate.PlaywrightService, c
	} else if len(command) == 1 {
		command = []string{"sh", "-c", command[0]}
	}
	ec, err := execCommand(o, orchestrate.ExecOptions{
		Service: service,
		Args:    append([]string{"env", "PLAYWRIGHT_TRACE=all"}, command...),
	})
	if err != nil {
		return 0, err
	}
	argv := engine.Current().Argv(ec.Args)
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = ec.Dir
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = c.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}

func newRetestCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "retest <repo|tests> <test location...>",
		Short: "Run browser tests again, keeping their traces in each test's history",
		Long: "Runs tests by their file and line with PLAYWRIGHT_TRACE=all, so each keeps its\n" +
			"Playwright trace, and adds every trace to its test's history in\n" +
			"tests/history, with the commit the repo is at. A repo's tests run with\n" +
			"bin/rails test where neptuno exec runs them; with tests, the integration tests that\n" +
			"span repos run with npx playwright test in the playwright service, in\n" +
			"tests/. The dashboard's r runs this, and its h shows a test's history.\n\n" +
			"Exits with the tests' status.",
		Example: "  neptuno retest shop test/system/checkout_test.rb:12\n" +
			"  neptuno retest tests checkout.spec.ts:8 cart.spec.ts",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := loadOrchestrator(cmd)
			if err != nil {
				return err
			}
			o.Runner = orchestrate.ExecRunner{Out: cmd.ErrOrStderr(), Err: cmd.ErrOrStderr()}
			repo := args[0]
			if repo == "tests" || repo == "shared" {
				repo = orchestrate.SharedTraces
			}
			if repo != orchestrate.SharedTraces && !o.Project.IsRepo(repo) {
				return fmt.Errorf("no repo named %q; neptuno status lists them, and tests runs the integration tests in tests/", args[0])
			}
			out := cmd.ErrOrStderr()
			traces, status, err := runAndKeep(o, out, repo, orchestrate.RetestCommand(repo, args[1:]))
			if err != nil {
				return err
			}
			if n := len(traces); n > 0 {
				fmt.Fprintf(out, "Kept %d trace%s in the tests' history\n", n, plural(n))
			}
			if status != 0 {
				return exitStatus(status)
			}
			return nil
		},
	}
}
