package tui

import (
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
)

// getenv reads an environment variable. Tests replace it.
var getenv = os.Getenv

// editorCommand is the user's $EDITOR split into the program and its
// arguments, such as "code --wait", or vim when $EDITOR is unset.
func editorCommand() []string {
	if fields := strings.Fields(getenv("EDITOR")); len(fields) > 0 {
		return fields
	}
	return []string{"vim"}
}

// editorNote says why the editor can't open for r now; empty means it can.
func (m *dashboard) editorNote(r orchestrate.ServiceStatus) string {
	if !r.Repo {
		return r.Name + " is a container; the editor works on repos"
	}
	if _, err := os.Stat(m.repoDir(r.Name)); err != nil {
		return "repos/" + r.Name + " is not checked out"
	}
	if name := editorCommand()[0]; !hasCommand(name) {
		return name + " is not installed; set EDITOR to your editor"
	}
	return ""
}

func hasCommand(name string) bool {
	_, err := lookPath(name)
	return err == nil
}

// editor runs $EDITOR on a repo's folder with the terminal, coming back to
// the dashboard when it quits.
func (m *dashboard) editor(r orchestrate.ServiceStatus) tea.Cmd {
	if note := m.editorNote(r); note != "" {
		m.message = note
		return nil
	}
	args := editorCommand()
	cmd := exec.Command(args[0], append(args[1:], ".")...)
	cmd.Dir = m.repoDir(r.Name)
	action := args[0] + " in " + r.Name
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return doneMsg{action, err} })
}
