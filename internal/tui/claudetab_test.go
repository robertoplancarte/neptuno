package tui

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestClaudeTabComesFirstOnTheProjectOnly(t *testing.T) {
	fakeClaude(t)
	m := newTestDashboard()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	if strings.Contains(m.tabTitle(), "Claude") {
		t.Errorf("a repo's tabs offer Claude: %s", m.tabTitle())
	}
	m.selectProject()
	title := m.tabTitle()
	if c, i := strings.Index(title, "Claude"), strings.Index(title, "Info"); c < 0 || c > i {
		t.Fatalf("project tabs %q: want Claude before Info", title)
	}
	key(m, "[")
	if m.tab != tabClaude {
		t.Fatalf("[ from Info went to tab %d, want Claude", m.tab)
	}
	if view := m.View(); !strings.Contains(view, "to run Claude Code here") || !strings.Contains(view, "talk to Claude") {
		t.Errorf("Claude tab before it starts:\n%s", view)
	}
	key(m, "[")
	if m.tab != tabActions {
		t.Errorf("[ from Claude went to tab %d, want Actions (wrapping)", m.tab)
	}
	key(m, "]", "]")
	if m.tab != tabInfo {
		t.Errorf("] ] from Actions went to tab %d, want Info", m.tab)
	}
	key(m, "[", "down")
	if m.onProject || m.tab != tabInfo {
		t.Errorf("leaving the project on its Claude tab: on project %t, tab %d; want a repo's Info", m.onProject, m.tab)
	}
}

// pump delivers the dashboard's Claude messages until the screen shows want.
func pump(t *testing.T, m *dashboard, cmd tea.Cmd, want string) tea.Cmd {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(m.View(), want) {
			return cmd
		}
		if cmd == nil {
			break
		}
		ch := make(chan tea.Msg, 1)
		go func() { ch <- cmd() }()
		select {
		case msg := <-ch:
			_, cmd = m.Update(msg)
		case <-time.After(time.Until(deadline)):
		}
	}
	t.Fatalf("the Claude tab never showed %q:\n%s", want, m.View())
	return nil
}

// fakeClaude stands in for claude: it prints its arguments and waits.
func fakeClaude(t *testing.T) {
	claudeCommand = func(args ...string) *exec.Cmd {
		return exec.Command("sh", append([]string{"-c", `echo "fake claude args:$*"; read _`, "sh"}, args...)...)
	}
	t.Cleanup(func() { claudeCommand = defaultClaudeCommand })
}

func TestDashboardStartsOnClaude(t *testing.T) {
	fakeClaude(t)
	m := newDashboard(DashboardOptions{Project: "acme", Root: t.TempDir(), Status: dashboardRows,
		StartClaude: true, ClaudeArgs: []string{"--continue"}})
	m.Update(statusMsg(dashboardRows()))
	if !m.onProject || m.tab != tabClaude {
		t.Fatalf("starts on project %t, tab %d; want the Project box's Claude tab", m.onProject, m.tab)
	}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	if m.claudeTab == nil || !m.claudeHasKeys() {
		t.Fatalf("Claude did not start with the keyboard: %v, message %q", m.claudeTab, m.message)
	}
	pump(t, m, cmd, "fake claude args:--continue")
	if m.opts.ClaudeArgs != nil {
		t.Errorf("the arguments stay for the next Claude: %q", m.opts.ClaudeArgs)
	}
	m.claudeTab.stop()

	// Without claude, it opens on the Project box's neighbors as before.
	claudeCommand = func(...string) *exec.Cmd { return exec.Command("no-such-claude-binary") }
	m = newDashboard(DashboardOptions{Project: "acme", Status: dashboardRows, StartClaude: true})
	m.Update(statusMsg(dashboardRows()))
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	if m.onProject || m.tab != tabInfo || m.claudeTab != nil {
		t.Errorf("without claude: on project %t, tab %d, term %v", m.onProject, m.tab, m.claudeTab)
	}
}

func TestClaudeKeyGoesToTheClaudeTab(t *testing.T) {
	fakeClaude(t)
	m := newTestDashboard()
	m.opts.Root = t.TempDir()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	key(m, "down") // docs, a host repo: c works on any row
	cmd := key(m, "c")
	if !m.onProject || m.tab != tabClaude || !m.claudeHasKeys() {
		t.Fatalf("c: on project %t, tab %d, keys %t", m.onProject, m.tab, m.claudeHasKeys())
	}
	pump(t, m, cmd, "fake claude args:")
	term := m.claudeTab
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	key(m, "down", "c")
	if m.claudeTab != term || !m.claudeHasKeys() {
		t.Error("c again did not return to the running Claude")
	}
	term.stop()
}

func TestClaudeTabRunsClaudeInThePanel(t *testing.T) {
	claudeCommand = func(...string) *exec.Cmd {
		return exec.Command("sh", "-c", `printf 'fake claude in %s\n' "$PWD"; read line; printf 'you said %s\n' "$line"; read _`)
	}
	t.Cleanup(func() { claudeCommand = defaultClaudeCommand })

	m := newTestDashboard()
	m.opts.Root = t.TempDir()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m.selectProject()
	m.tab = tabClaude

	cmd := key(m, "enter")
	if m.claudeTab == nil || !m.claudeFocus {
		t.Fatalf("enter did not start Claude: %v, focus %t, message %q", m.claudeTab, m.claudeFocus, m.message)
	}
	cmd = pump(t, m, cmd, "fake claude in")
	if view := m.View(); !strings.Contains(view, "ctrl+] to leave") || !strings.Contains(view, "back to the dashboard") {
		t.Errorf("focused Claude tab does not say how to leave:\n%s", view)
	}
	cols, rows := m.claudeTab.vt.Size()
	if wantCols, wantRows := m.claudeSize(); cols != wantCols || rows != wantRows {
		t.Errorf("terminal is %dx%d, want the panel's %dx%d", cols, rows, wantCols, wantRows)
	}

	// Keys go to Claude, even the dashboard's own.
	key(m, "q", "u")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	cmd = pump(t, m, cmd, "you said qu")
	if !m.onProject || m.tab != tabClaude {
		t.Fatalf("keys for Claude moved the dashboard: on project %t, tab %d", m.onProject, m.tab)
	}

	// ctrl+] gives the keyboard back; Claude keeps running.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	if m.claudeFocus || m.claudeTab.exited() {
		t.Fatalf("ctrl+]: focus %t, exited %t", m.claudeFocus, m.claudeTab.exited())
	}
	key(m, "]")
	if m.tab != tabInfo {
		t.Errorf("] after ctrl+] went to tab %d, want Info", m.tab)
	}
	key(m, "[", "enter")
	if !m.claudeFocus {
		t.Fatal("enter did not go back to the running Claude")
	}

	// esc in the dashboard doesn't quit it while Claude runs.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	if cmd := key(m, "esc"); cmd != nil || !strings.Contains(m.message, "q quits both") {
		t.Fatalf("esc outside Claude: cmd %v, message %q", cmd != nil, m.message)
	}
	key(m, "enter")

	// When Claude quits, the tab says so and enter starts it again.
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	pump(t, m, cmd, "Claude Code exited")
	if m.claudeHasKeys() {
		t.Error("Claude exited but still has the keyboard")
	}
	if !strings.Contains(m.View(), "to run Claude Code here") {
		t.Errorf("exited Claude tab:\n%s", m.View())
	}
	m.claudeTab.stop()
}

func TestClaudeTabWithoutClaude(t *testing.T) {
	claudeCommand = func(...string) *exec.Cmd { return exec.Command("no-such-claude-binary") }
	t.Cleanup(func() { claudeCommand = defaultClaudeCommand })
	m := newTestDashboard()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m.selectProject()
	m.tab = tabClaude
	if cmd := key(m, "enter"); cmd != nil || m.claudeTab != nil || !strings.Contains(m.message, "not installed") {
		t.Errorf("enter without claude: cmd %v, term %v, message %q", cmd != nil, m.claudeTab, m.message)
	}
	if !strings.Contains(m.View(), "not installed") {
		t.Errorf("Claude tab without claude:\n%s", m.View())
	}
}

func TestKeyBytes(t *testing.T) {
	for _, c := range []struct {
		key       tea.KeyMsg
		appCursor bool
		want      string
	}{
		{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("hé")}, false, "hé"},
		{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x"), Alt: true}, false, "\x1bx"},
		{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a\nb"), Paste: true}, false, "\x1b[200~a\nb\x1b[201~"},
		{tea.KeyMsg{Type: tea.KeyEnter}, false, "\r"},
		{tea.KeyMsg{Type: tea.KeyEsc}, false, "\x1b"},
		{tea.KeyMsg{Type: tea.KeyBackspace}, false, "\x7f"},
		{tea.KeyMsg{Type: tea.KeyCtrlC}, false, "\x03"},
		{tea.KeyMsg{Type: tea.KeyTab}, false, "\t"},
		{tea.KeyMsg{Type: tea.KeyShiftTab}, false, "\x1b[Z"},
		{tea.KeyMsg{Type: tea.KeySpace}, false, " "},
		{tea.KeyMsg{Type: tea.KeyUp}, false, "\x1b[A"},
		{tea.KeyMsg{Type: tea.KeyUp}, true, "\x1bOA"},
		{tea.KeyMsg{Type: tea.KeyLeft}, false, "\x1b[D"},
		{tea.KeyMsg{Type: tea.KeyDelete}, false, "\x1b[3~"},
	} {
		if got := keyBytes(c.key, c.appCursor); got != c.want {
			t.Errorf("keyBytes(%v, %t) = %q, want %q", c.key, c.appCursor, got, c.want)
		}
	}
}

func TestClaudeStartsWithSettings(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--continue"}, "args:--settings {} --continue"},
		{[]string{"--settings", "mine"}, "args:--settings mine"},
	} {
		fakeClaude(t)
		m := newTestDashboard()
		m.opts.Root, m.opts.ClaudeSettings, m.opts.ClaudeArgs = t.TempDir(), "{}", tt.args
		m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
		pump(t, m, key(m, "c"), tt.want)
		m.claudeTab.stop()
	}
}

func TestEscGoesToClaude(t *testing.T) {
	claudeCommand = func(...string) *exec.Cmd {
		return exec.Command("sh", "-c", `stty raw -echo; echo ready; dd bs=1 count=1 2>/dev/null | od -An -tx1; sleep 5`)
	}
	t.Cleanup(func() { claudeCommand = defaultClaudeCommand })
	m := newTestDashboard()
	m.opts.Root = t.TempDir()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	cmd := pump(t, m, key(m, "c"), "ready")
	defer m.claudeTab.stop()
	key(m, "esc")
	if !m.claudeHasKeys() {
		t.Error("esc took the keyboard from Claude")
	}
	pump(t, m, cmd, "1b")
}
