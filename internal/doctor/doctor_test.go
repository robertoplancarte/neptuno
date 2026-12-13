package doctor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSeen(t *testing.T) {
	dir := t.TempDir()
	ConfigDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { ConfigDir = defaultConfigDir })
	if Seen() {
		t.Fatal("seen before the doctor ran")
	}
	if err := MarkSeen(); err != nil {
		t.Fatal(err)
	}
	if !Seen() {
		t.Error("not seen after MarkSeen")
	}
}

func TestToolInstalled(t *testing.T) {
	onlyPodman := func(name string) error {
		if name == "podman" {
			return nil
		}
		return errors.New("not found")
	}
	engine := Tools[1]
	if !engine.Installed(onlyPodman) {
		t.Error("podman alone should satisfy the container engine")
	}
	if Tools[0].Installed(onlyPodman) {
		t.Error("git found where only podman is")
	}
	if got := strings.Join(engine.InstallArgs(), " "); got != "brew install --cask docker-desktop" {
		t.Errorf("install args = %q", got)
	}
}

func setting(id string) Setting {
	for _, s := range Settings {
		if s.ID == id {
			return s
		}
	}
	panic(id)
}

func TestLazygitConfigApply(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lazygit", "config.yml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := "# mine\ngui:\n  theme:\n    activeBorderColor: [green]\n  showCommandLog: false # quiet\nos:\n  editPreset: nvim\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadLazygitConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Empty || !c.Has(setting("hide-command-log")) || c.Has(setting("numstat")) {
		t.Fatalf("empty %t, hide-command-log %t, numstat %t", c.Empty, c.Has(setting("hide-command-log")), c.Has(setting("numstat")))
	}

	// Turn on word diffs and line counts; hide-command-log, set but not
	// chosen, goes back to lazygit's default.
	if err := c.Apply([]string{"word-diff", "numstat"}, true); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	got := string(b)
	for _, want := range []string{"# mine", "activeBorderColor", "editPreset: nvim", "showNumstatInFilesView: true", "--color-words", "delta --{{colorScheme}}"} {
		if !strings.Contains(got, want) {
			t.Errorf("config lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "showCommandLog") {
		t.Errorf("showCommandLog not removed:\n%s", got)
	}

	c, err = LoadLazygitConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Has(setting("word-diff")) || !c.Has(setting("numstat")) {
		t.Error("settings not read back")
	}
	// Turning everything off drops the keys and the sections they leave
	// empty, but keeps the developer's own.
	if err := c.Apply(nil, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if got := string(b); strings.Contains(got, "git:") || strings.Contains(got, "showNumstat") || !strings.Contains(got, "activeBorderColor") {
		t.Errorf("after turning all off:\n%s", got)
	}
}

func TestLazygitConfigMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lazygit", "config.yml")
	c, err := LoadLazygitConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Empty {
		t.Error("missing config is not empty")
	}
	if err := c.Apply([]string{"ignore-whitespace", "divergence"}, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	want := "git:\n  ignoreWhitespaceInDiffView: true\ngui:\n  showDivergenceFromBaseBranch: arrowAndNumber\n"
	if string(b) != want {
		t.Errorf("config =\n%s\nwant\n%s", b, want)
	}
}

func TestLazygitConfigPath(t *testing.T) {
	t.Setenv("LG_CONFIG_FILE", "/a/one.yml,/a/two.yml")
	if p, _ := LazygitConfigPath(); p != "/a/one.yml" {
		t.Errorf("LG_CONFIG_FILE: %s", p)
	}
	t.Setenv("LG_CONFIG_FILE", "")
	t.Setenv("XDG_CONFIG_HOME", "/x")
	if p, _ := LazygitConfigPath(); p != "/x/lazygit/config.yml" {
		t.Errorf("XDG_CONFIG_HOME: %s", p)
	}
}
