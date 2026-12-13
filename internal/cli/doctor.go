package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/robertoplancarte/neptuno/internal/doctor"
	"github.com/robertoplancarte/neptuno/internal/tui"
	"github.com/spf13/cobra"
)

// These stand in for the menu, the PATH and running brew. Tests replace
// them.
var (
	runDoctorMenu  = tui.RunDoctor
	doctorLookPath = func(name string) error { _, err := exec.LookPath(name); return err }
	runInstall     = func(args []string, out, errOut io.Writer) error {
		c := exec.Command(args[0], args[1:]...)
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, out, errOut
		return c.Run()
	}
	interactive = func() bool {
		return isatty.IsTerminal(os.Stdin.Fd()) && isatty.IsTerminal(os.Stdout.Fd())
	}
)

// EnvSkipDoctor, set to anything, keeps neptuno from showing the doctor's
// menu on its first run, as CI does.
const EnvSkipDoctor = "NEPTUNO_SKIP_DOCTOR"

func newDoctorCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the tools Neptuno uses, install missing ones and set up lazygit",
		Long: "Shows the tools Neptuno uses and which are missing, installs the ones you\n" +
			"pick with Homebrew, and turns lazygit settings on or off: word diffs,\n" +
			"hiding whitespace changes, line counts per file and more. Neptuno shows\n" +
			"this menu by itself the first time it runs on a machine.\n\n" +
			"Outside a terminal it prints what is installed and which lazygit settings\n" +
			"are on.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !interactive() {
				return printDoctorReport(cmd.OutOrStdout())
			}
			return runDoctor(cmd, false)
		},
	}
}

// firstRunCommands are the commands that show the doctor's menu on
// neptuno's first run on a machine: the ones a developer types, not the
// ones neptuno runs itself in tmux windows.
var firstRunCommands = []string{"init", "add", "up"}

// firstRunDoctor shows the doctor's menu the first time neptuno runs
// interactively on this machine, before the command does its work.
func firstRunDoctor(cmd *cobra.Command) {
	if cmd.HasParent() && !slices.Contains(firstRunCommands, cmd.Name()) {
		return
	}
	if os.Getenv(EnvSkipDoctor) != "" || os.Getenv("CI") != "" || !interactive() || doctor.Seen() {
		return
	}
	if err := runDoctor(cmd, true); err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "neptuno doctor: %v\n", err)
	}
	fmt.Fprintln(cmd.OutOrStdout())
}

// runDoctor shows the menu, then installs and applies what was picked.
func runDoctor(cmd *cobra.Command, firstRun bool) error {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	brew := doctorLookPath("brew") == nil
	var tools []tui.DoctorTool
	for _, t := range doctor.Tools {
		dt := tui.DoctorTool{Name: t.Name, Description: t.Description, Required: t.Required,
			Installed: t.Installed(doctorLookPath), Installable: brew}
		if !brew {
			dt.Hint = "no Homebrew; " + t.Manual
		}
		tools = append(tools, dt)
	}

	lgPath, err := doctor.LazygitConfigPath()
	var cfg *doctor.LazygitConfig
	if err == nil {
		cfg, err = doctor.LoadLazygitConfig(lgPath)
	}
	if err != nil {
		fmt.Fprintf(errOut, "Can't read lazygit's config, so its settings are left out: %v\n", err)
	}
	var settings []tui.DoctorSetting
	if cfg != nil {
		for _, s := range doctor.Settings {
			settings = append(settings, tui.DoctorSetting{ID: s.ID, Description: s.Description,
				On: cfg.Has(s) || cfg.Empty && s.Recommended})
		}
	}

	choice, err := runDoctorMenu(tui.DoctorOptions{FirstRun: firstRun, Tools: tools, Settings: settings, LazygitPath: lgPath})
	if markErr := doctor.MarkSeen(); markErr != nil && firstRun {
		fmt.Fprintf(errOut, "Can't record that the doctor ran, so it will show again: %v\n", markErr)
	}
	if errors.Is(err, tui.ErrCancelled) {
		if firstRun {
			fmt.Fprintln(out, "Skipped. Run `neptuno doctor` any time to see it again.")
		}
		return nil
	}
	if err != nil {
		return err
	}

	var failed []string
	for _, name := range choice.Install {
		i := slices.IndexFunc(doctor.Tools, func(t doctor.Tool) bool { return t.Name == name })
		t := doctor.Tools[i]
		args := t.InstallArgs()
		fmt.Fprintf(out, "Installing %s: %s\n", t.Name, strings.Join(args, " "))
		if err := runInstall(args, out, errOut); err != nil {
			fmt.Fprintf(errOut, "Installing %s failed: %v\n", t.Name, err)
			failed = append(failed, t.Name)
			continue
		}
		if t.After != "" {
			fmt.Fprintf(out, "Installed %s; now %s.\n", t.Name, t.After)
		}
	}

	if cfg != nil && !(cfg.Empty && len(choice.Settings) == 0) {
		if err := cfg.Apply(choice.Settings, doctorLookPath("delta") == nil); err != nil {
			return err
		}
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Fprintf(out, "Saved lazygit's settings in %s.\n", lgPath)
	}
	if len(failed) > 0 {
		return fmt.Errorf("could not install %s", strings.Join(failed, ", "))
	}
	return nil
}

// printDoctorReport prints what the menu would show.
func printDoctorReport(out io.Writer) error {
	brew := doctorLookPath("brew") == nil
	fmt.Fprintln(out, "Tools")
	for _, t := range doctor.Tools {
		switch {
		case t.Installed(doctorLookPath):
			fmt.Fprintf(out, "  ok       %s\n", t.Name)
		case brew:
			fmt.Fprintf(out, "  missing  %s: %s\n", t.Name, strings.Join(t.InstallArgs(), " "))
		default:
			fmt.Fprintf(out, "  missing  %s: %s\n", t.Name, t.Manual)
		}
	}
	path, err := doctor.LazygitConfigPath()
	if err != nil {
		return err
	}
	cfg, err := doctor.LoadLazygitConfig(path)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\nlazygit settings, in %s\n", path)
	for _, s := range doctor.Settings {
		state := "off"
		if cfg.Has(s) {
			state = "on "
		}
		fmt.Fprintf(out, "  %s      %s\n", state, s.Description)
	}
	return nil
}
