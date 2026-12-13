// Package doctor checks the tools Neptuno uses, installs the missing ones
// with Homebrew, and sets up the developer's lazygit. `neptuno doctor`
// shows its menu, and so does the first interactive run of neptuno on a
// machine.
package doctor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Tool is a program Neptuno uses or works well with.
type Tool struct {
	// Name is how the menu shows it.
	Name        string
	Description string
	// Required tools are ones Neptuno can't run without.
	Required bool
	// Commands are the programs that provide it; any one on the PATH
	// will do.
	Commands []string
	// Brew is what `brew install` takes to install it.
	Brew []string
	// Manual says how to install it without Homebrew.
	Manual string
	// After says what to do once it is installed, if anything.
	After string
}

// Tools are the tools the doctor checks, required ones first.
var Tools = []Tool{
	{
		Name: "git", Description: "clones repos and shows their branch and commit",
		Required: true, Commands: []string{"git"}, Brew: []string{"git"},
		Manual: "install git with your package manager",
	},
	{
		Name: "Docker or Podman", Description: "runs the project's containers",
		Required: true, Commands: []string{"docker", "podman"}, Brew: []string{"--cask", "docker-desktop"},
		Manual: "install Docker (https://docs.docker.com/engine/install/) or Podman",
		After:  "open Docker Desktop once so it starts the engine",
	},
	{
		Name: "tmux or Rex", Description: "runs each repo's processes in a window",
		Required: true, Commands: []string{"tmux", "rex"}, Brew: []string{"tmux"},
		Manual: "install tmux 3.2 or newer with your package manager",
	},
	{
		Name: "Claude Code", Description: "runs in the dashboard's Claude tab",
		Commands: []string{"claude"}, Brew: []string{"--cask", "claude-code"},
		Manual: "curl -fsSL https://claude.ai/install.sh | bash",
	},
	{
		Name: "difi", Description: "reviews a repo's changes from the Difi tab",
		Commands: []string{"difi"}, Brew: []string{"difi"},
		Manual: "go install github.com/xguot/difi/cmd/difi@latest",
	},
	{
		Name: "lazygit", Description: "a terminal UI for git: stage, commit, branch, rebase",
		Commands: []string{"lazygit"}, Brew: []string{"lazygit"},
		Manual: "see https://github.com/jesseduffield/lazygit#installation",
	},
	{
		Name: "delta", Description: "syntax-highlighted diffs, for git and lazygit",
		Commands: []string{"delta"}, Brew: []string{"git-delta"},
		Manual: "see https://dandavison.github.io/delta/installation.html",
	},
}

// Installed says whether one of the tool's commands is on the PATH.
func (t Tool) Installed(lookPath func(string) error) bool {
	for _, c := range t.Commands {
		if lookPath(c) == nil {
			return true
		}
	}
	return false
}

// InstallArgs is the brew command line that installs the tool.
func (t Tool) InstallArgs() []string {
	return append([]string{"brew", "install"}, t.Brew...)
}

// ConfigDir is Neptuno's per-user config folder. Tests replace it.
var ConfigDir = defaultConfigDir

func defaultConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "neptuno"), nil
}

// seenFile records that the doctor has run on this machine.
func seenFile() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "doctor.json"), nil
}

// Seen says whether the doctor has run on this machine before. When it
// can't tell, it says yes, so neptuno doesn't show the menu every time.
func Seen() bool {
	path, err := seenFile()
	if err != nil {
		return true
	}
	_, err = os.Stat(path)
	return !errors.Is(err, os.ErrNotExist)
}

// MarkSeen records that the doctor has run, so neptuno doesn't show its
// menu on its own again.
func MarkSeen() error {
	path, err := seenFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(map[string]string{"ran_at": time.Now().UTC().Format(time.RFC3339)})
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
