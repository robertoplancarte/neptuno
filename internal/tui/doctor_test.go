package tui

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func doctorKeys(m *doctorMenu, keys ...string) {
	for _, k := range keys {
		switch k {
		case "enter":
			m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		case " ":
			m.Update(tea.KeyMsg{Type: tea.KeySpace})
		default:
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		}
	}
}

func TestDoctorMenu(t *testing.T) {
	m := newDoctorMenu(DoctorOptions{
		FirstRun: true,
		Tools: []DoctorTool{
			{Name: "git", Required: true, Installed: true, Installable: true},
			{Name: "tmux or Rex", Required: true, Installable: true, Description: "windows"},
			{Name: "lazygit", Installable: true},
		},
		Settings: []DoctorSetting{
			{ID: "word-diff", Description: "word diffs", On: true},
			{ID: "icons", Description: "icons"},
		},
		LazygitPath: "/home/dev/lazygit/config.yml",
	})
	view := m.View()
	for _, want := range []string{"Welcome to Neptuno", "neptuno doctor", "✓", "git", "[x] tmux or Rex", "(required)", "word diffs", "/home/dev/lazygit/config.yml", "skip for now"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}
	// Missing tools start checked; the installed one is skipped by the
	// cursor. Uncheck lazygit, check icons.
	doctorKeys(m, "j", " ", "j", "j", " ", "enter")
	if !m.done {
		t.Fatal("enter did not finish")
	}
	c := m.choice()
	if !slices.Equal(c.Install, []string{"tmux or Rex"}) || !slices.Equal(c.Settings, []string{"word-diff", "icons"}) {
		t.Errorf("choice = %+v", c)
	}
}

func TestDoctorMenuWithoutBrew(t *testing.T) {
	m := newDoctorMenu(DoctorOptions{Tools: []DoctorTool{{Name: "lazygit", Hint: "no Homebrew; go install lazygit"}}})
	if c := m.choice(); len(c.Install) != 0 {
		t.Errorf("a tool neptuno can't install is checked: %+v", c)
	}
	if view := m.View(); !strings.Contains(view, "✗") || !strings.Contains(view, "go install lazygit") || strings.Contains(view, "Welcome") {
		t.Errorf("view:\n%s", view)
	}
}
