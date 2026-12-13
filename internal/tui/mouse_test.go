package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/hinshun/vt10x"
)

// at finds text on the dashboard's screen, as the column and line a click
// on its first cell reports.
func at(t *testing.T, m *dashboard, text string) (x, y int) {
	t.Helper()
	for y, line := range strings.Split(m.View(), "\n") {
		plain := ansi.Strip(line)
		if i := strings.Index(plain, text); i >= 0 {
			return ansi.StringWidth(plain[:i]), y
		}
	}
	t.Fatalf("%q is not on screen:\n%s", text, m.View())
	return 0, 0
}

// click clicks the first cell of text on the dashboard's screen.
func click(t *testing.T, m *dashboard, text string) tea.Cmd {
	t.Helper()
	x, y := at(t, m, text)
	_, cmd := m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	return cmd
}

func TestClickMovesTheCursorAndTab(t *testing.T) {
	m := newTestDashboard()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})

	click(t, m, "postgres")
	if r, ok := m.current(); !ok || r.Name != "postgres" {
		t.Fatalf("click on postgres: cursor on %q", r.Name)
	}
	click(t, m, "docs")
	if r, ok := m.current(); !ok || r.Name != "docs" {
		t.Fatalf("click on docs: cursor on %q", r.Name)
	}
	click(t, m, "Env")
	if m.tab != tabEnv {
		t.Errorf("click on the Env tab: tab %d", m.tab)
	}
	click(t, m, "Logs")
	if m.tab != tabLogs {
		t.Errorf("click on the Logs tab: tab %d", m.tab)
	}
	click(t, m, "acme")
	if !m.onProject {
		t.Fatal("click in the Project box did not select it")
	}
	click(t, m, "Claude")
	if m.tab != tabClaude {
		t.Errorf("click on the Claude tab: tab %d", m.tab)
	}
	// The Services box's border goes to the list.
	click(t, m, "Services 1")
	if r, ok := m.current(); m.onProject || !ok || r.Name != "postgres" {
		t.Errorf("click on the Services title: on project %t, cursor on %q", m.onProject, r.Name)
	}
	if m.tab != tabInfo {
		t.Errorf("leaving the project on its Claude tab by click: tab %d, want Info", m.tab)
	}
}

func TestClickOutsideClaudeTakesTheKeyboardBack(t *testing.T) {
	fakeClaude(t)
	m := newTestDashboard()
	m.opts.Root = t.TempDir()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m.selectProject()
	m.tab = tabClaude

	// A click in the panel starts Claude, with the keyboard.
	cmd := click(t, m, "to run Claude Code here")
	if m.claudeTab == nil || !m.claudeHasKeys() {
		t.Fatalf("click in the Claude tab did not start Claude: %v, message %q", m.claudeTab, m.message)
	}
	pump(t, m, cmd, "fake claude args:")
	term := m.claudeTab

	// A click on a row leaves Claude, and goes to the row.
	click(t, m, "postgres")
	if m.claudeFocus || m.claudeHasKeys() {
		t.Error("click outside Claude left it the keyboard")
	}
	if r, ok := m.current(); m.onProject || !ok || r.Name != "postgres" {
		t.Errorf("click on postgres from Claude: on project %t, cursor on %q", m.onProject, r.Name)
	}
	if term.exited() {
		t.Fatal("leaving Claude by click stopped it")
	}
	// Keys work on the dashboard again.
	key(m, "]")
	if m.tab != tabEnv {
		t.Errorf("] after leaving Claude went to tab %d, want Env", m.tab)
	}

	// A click on the Claude tab returns to the running Claude.
	click(t, m, "acme")
	click(t, m, "Claude")
	if !m.claudeHasKeys() || m.claudeTab != term {
		t.Fatalf("click on the Claude tab: keys %t", m.claudeHasKeys())
	}
	// A click on another tab leaves it, and one in its panel comes back.
	click(t, m, "Info")
	if m.claudeFocus || m.tab != tabInfo {
		t.Errorf("click on Info from Claude: focus %t, tab %d", m.claudeFocus, m.tab)
	}
	click(t, m, "Claude")
	m.claudeFocus = false
	click(t, m, "fake claude args:")
	if !m.claudeHasKeys() {
		t.Error("click in Claude's panel did not hand it the keyboard")
	}
	// A click on the key bar does nothing.
	click(t, m, "back to the dashboard")
	if !m.claudeHasKeys() {
		t.Error("click on the key bar took Claude's keyboard")
	}
	term.stop()
}

func TestWheelScrollsTheList(t *testing.T) {
	m := newTestDashboard()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	x, y := at(t, m, "docs") // the first "api" is in the right panel
	m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	if r, _ := m.current(); r.Name != "docs" {
		t.Errorf("wheel down from api: cursor on %q, want docs", r.Name)
	}
	m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	if r, _ := m.current(); r.Name != "api" {
		t.Errorf("wheel up from docs: cursor on %q, want api", r.Name)
	}
}

func TestMouseBytes(t *testing.T) {
	press := tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}
	release := tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease}
	wheel := tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress, Ctrl: true}
	drag := tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionMotion}
	sgr := vt10x.ModeMouseButton | vt10x.ModeMouseSgr
	for _, c := range []struct {
		msg  tea.MouseMsg
		mode vt10x.ModeFlag
		want string
	}{
		{press, 0, ""},
		{press, sgr, "\x1b[<0;3;2M"},
		{release, sgr, "\x1b[<0;3;2m"},
		{wheel, sgr, "\x1b[<81;3;2M"},
		{drag, sgr, ""},
		{drag, sgr | vt10x.ModeMouseMotion, "\x1b[<32;3;2M"},
		{press, vt10x.ModeMouseButton, "\x1b[M \x23\x22"},
		{release, vt10x.ModeMouseButton, "\x1b[M#\x23\x22"},
		{release, vt10x.ModeMouseX10, ""},
	} {
		if got := mouseBytes(c.msg, 2, 1, c.mode); got != c.want {
			t.Errorf("mouseBytes(%v, mode %b) = %q, want %q", c.msg, c.mode, got, c.want)
		}
	}
}
