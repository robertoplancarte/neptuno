package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
)

// lookPath finds a command on the PATH. Tests replace it.
var lookPath = defaultLookPath

var defaultLookPath = exec.LookPath

// repoDir is where a repo is checked out: repos/<name> in the project.
func (m *dashboard) repoDir(name string) string {
	return filepath.Join(m.opts.Root, "repos", name)
}

// lazygitText is the Lazygit tab: what enter opens, or why it can't.
func (m *dashboard) lazygitText(r orchestrate.ServiceStatus) string {
	if !r.Repo {
		return r.Name + " is a container from compose.yml.\nLazygit works on repos, in their folder under repos/."
	}
	lines := []string{nameStyle.Render(r.Name), ""}
	add := func(label, value string) {
		lines = append(lines, labelStyle.Render(padRight(label, 11))+value)
	}
	add("Folder", "repos/"+r.Name)
	if g := r.Git; g != nil {
		add("Branch", g.Branch+" at "+g.Commit)
		if g.Dirty {
			add("Changes", warnStyle.Render("uncommitted changes"))
		} else {
			add("Changes", okStyle.Render("clean"))
		}
	}
	lines = append(lines, "")
	switch note := m.lazygitNote(r); {
	case note != "":
		lines = append(lines, warnStyle.Render(note))
	default:
		lines = append(lines,
			"Press "+keyStyle.Render("enter")+" (or "+keyStyle.Render("g")+" from any tab) to open lazygit in repos/"+r.Name+".",
			labelStyle.Render("It runs on the host and takes this pane; quit it with q to come back here."))
	}
	return strings.Join(lines, "\n")
}

// lazygitNote says why lazygit can't open for r now; empty means it can.
func (m *dashboard) lazygitNote(r orchestrate.ServiceStatus) string {
	if !r.Repo {
		return r.Name + " is a container; lazygit works on repos"
	}
	if _, err := os.Stat(m.repoDir(r.Name)); err != nil {
		return "repos/" + r.Name + " is not checked out"
	}
	if _, err := lookPath("lazygit"); err != nil {
		return "lazygit is not installed; brew install lazygit"
	}
	return ""
}

// lazygit runs lazygit in a repo's folder with the terminal, coming back to
// the dashboard when it quits.
func (m *dashboard) lazygit(r orchestrate.ServiceStatus) tea.Cmd {
	if note := m.lazygitNote(r); note != "" {
		m.message = note
		return nil
	}
	return runLazygit(m.repoDir(r.Name), "lazygit in "+r.Name)
}

// runLazygit runs lazygit in dir with the terminal, reporting as action.
func runLazygit(dir, action string) tea.Cmd {
	cmd := exec.Command("lazygit")
	cmd.Dir = dir
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return doneMsg{action, err} })
}

// projectDir is the project folder, where the project's own checkout is.
func (m *dashboard) projectDir() string {
	if m.opts.Root != "" {
		return m.opts.Root
	}
	dir, _ := os.Getwd()
	return dir
}

// projectLazygitNote says why lazygit can't open in the project folder now;
// empty means it can.
func (m *dashboard) projectLazygitNote() string {
	if _, err := os.Stat(filepath.Join(m.projectDir(), ".git")); err != nil {
		return "the project folder is not a git checkout; run git init there"
	}
	if _, err := lookPath("lazygit"); err != nil {
		return "lazygit is not installed; brew install lazygit"
	}
	return ""
}

// projectLazygit runs lazygit in the project folder, where the repos show
// as submodules, coming back to the dashboard when it quits.
func (m *dashboard) projectLazygit() tea.Cmd {
	if note := m.projectLazygitNote(); note != "" {
		m.message = note
		return nil
	}
	return runLazygit(m.projectDir(), "lazygit in the project")
}

// projectLazygitText is the Project box's Lazygit tab.
func (m *dashboard) projectLazygitText() string {
	lines := []string{nameStyle.Render(m.opts.Project), ""}
	lines = append(lines, labelStyle.Render(padRight("Folder", 11))+m.projectDir(), "")
	if note := m.projectLazygitNote(); note != "" {
		return strings.Join(append(lines, warnStyle.Render(note)), "\n")
	}
	return strings.Join(append(lines,
		"Press "+keyStyle.Render("enter")+" here, or "+keyStyle.Render("g")+" on any Project tab,",
		"to open lazygit in the project folder, where the repos are submodules.",
		labelStyle.Render("It runs on the host and takes this pane; quit it with q to come back here."),
		"",
		labelStyle.Render("A repo's own Lazygit tab opens lazygit in repos/<repo>."),
	), "\n")
}

func padRight(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}
