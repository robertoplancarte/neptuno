package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/doctor"
	"github.com/robertoplancarte/neptuno/internal/tui"
)

// fakeDoctor sets up a machine with brew and git only, and a temp home for
// neptuno's and lazygit's config.
func fakeDoctor(t *testing.T) (lgConfig string, installs *[]string) {
	t.Helper()
	oldDir, oldMenu, oldLook, oldInstall, oldInteractive := doctor.ConfigDir, runDoctorMenu, doctorLookPath, runInstall, interactive
	t.Cleanup(func() {
		doctor.ConfigDir, runDoctorMenu, doctorLookPath, runInstall, interactive = oldDir, oldMenu, oldLook, oldInstall, oldInteractive
	})
	dir := t.TempDir()
	doctor.ConfigDir = func() (string, error) { return filepath.Join(dir, "neptuno"), nil }
	lgConfig = filepath.Join(dir, "lazygit", "config.yml")
	t.Setenv("LG_CONFIG_FILE", lgConfig)
	t.Setenv("CI", "")
	t.Setenv(EnvSkipDoctor, "")
	installed := map[string]bool{"brew": true, "git": true}
	doctorLookPath = func(name string) error {
		if installed[name] {
			return nil
		}
		return errors.New("not found")
	}
	installs = &[]string{}
	runInstall = func(args []string, _, _ io.Writer) error {
		*installs = append(*installs, strings.Join(args, " "))
		return nil
	}
	interactive = func() bool { return true }
	return lgConfig, installs
}

func TestFirstRunDoctor(t *testing.T) {
	lgConfig, installs := fakeDoctor(t)
	var shown []tui.DoctorOptions
	runDoctorMenu = func(opts tui.DoctorOptions) (tui.DoctorChoice, error) {
		shown = append(shown, opts)
		return tui.DoctorChoice{Install: []string{"lazygit"}, Settings: []string{"word-diff", "numstat"}}, nil
	}

	root := NewRootCommand()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"stacks"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(shown) != 0 {
		t.Fatal("stacks showed the first-run menu; only init, add, up and the dashboard do")
	}

	cmd := NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	firstRunDoctor(cmd)
	if len(shown) != 1 || !shown[0].FirstRun {
		t.Fatalf("first run showed %d menus", len(shown))
	}
	opts := shown[0]
	if opts.Tools[0].Name != "git" || !opts.Tools[0].Installed || opts.Tools[1].Installed || !opts.Tools[1].Installable {
		t.Errorf("tools = %+v", opts.Tools[:2])
	}
	var on []string
	for _, s := range opts.Settings {
		if s.On {
			on = append(on, s.ID)
		}
	}
	if strings.Join(on, ",") != "word-diff,ignore-whitespace,numstat,divergence,expand-panel,no-tips" {
		t.Errorf("a new lazygit config preselects %v, want the recommended settings", on)
	}
	if strings.Join(*installs, ";") != "brew install lazygit" {
		t.Errorf("installs = %v", *installs)
	}
	b, err := os.ReadFile(lgConfig)
	if err != nil || !strings.Contains(string(b), "--color-words") || !strings.Contains(string(b), "showNumstatInFilesView: true") {
		t.Errorf("lazygit config = %s, %v", b, err)
	}

	// Once it has run, it doesn't show by itself again.
	firstRunDoctor(cmd)
	if len(shown) != 1 {
		t.Error("the menu showed again on the second run")
	}
}

func TestFirstRunDoctorSkipped(t *testing.T) {
	lgConfig, installs := fakeDoctor(t)
	runDoctorMenu = func(tui.DoctorOptions) (tui.DoctorChoice, error) { return tui.DoctorChoice{}, tui.ErrCancelled }
	cmd := NewRootCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	firstRunDoctor(cmd)
	if !strings.Contains(out.String(), "neptuno doctor") || len(*installs) != 0 {
		t.Errorf("out %q, installs %v", out.String(), *installs)
	}
	if _, err := os.Stat(lgConfig); err == nil {
		t.Error("skipping wrote lazygit's config")
	}
	if !doctor.Seen() {
		t.Error("skipping did not record the run, so it would show every time")
	}
}

func TestDoctorReport(t *testing.T) {
	fakeDoctor(t)
	interactive = func() bool { return false }
	root := NewRootCommand()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"doctor"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ok       git", "missing  lazygit: brew install lazygit", "off      word diffs"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
}
