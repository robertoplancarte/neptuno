package tui

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/robertoplancarte/neptuno/internal/mcp"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
)

func TestProjectBoxIsSelectable(t *testing.T) {
	m := newTestDashboard()
	m.width, m.height = 140, 40

	key(m, "k")
	if !m.onProject || m.focusSection() != sectionProject {
		t.Fatalf("up from the first repo went to cursor %d, want the Project box", m.cursor)
	}
	if _, ok := m.current(); ok {
		t.Error("the Project box should leave no row under the cursor")
	}
	if m.cursorAt(0) {
		t.Error("api still shows as under the cursor while the Project box has it")
	}
	view := m.View()
	for _, want := range []string{"2 of 3 running", "◆ Repos       ● api", "○ docs", "◇ Services    ● postgres", "u up all"} {
		if !strings.Contains(view, want) {
			t.Errorf("project panel missing %q:\n%s", want, view)
		}
	}
	key(m, "k")
	if !m.onProject {
		t.Error("up from the Project box should stay there")
	}
	key(m, "]")
	if view := m.View(); !strings.Contains(view, "Envs belong to repos") {
		t.Errorf("the project's Env tab:\n%s", view)
	}
	key(m, "[", "j")
	if r, ok := m.current(); m.onProject || !ok || r.Name != "api" {
		t.Errorf("down from the Project box went to cursor %d, want api", m.cursor)
	}
}

func TestProjectBoxAboveAnEmptyRepoList(t *testing.T) {
	rows := []orchestrate.ServiceStatus{{Name: "postgres", Container: "running"}}
	m := newDashboard(DashboardOptions{Project: "acme", Status: func() []orchestrate.ServiceStatus { return rows }})
	m.Update(statusMsg(rows))
	if !m.onAddRepo {
		t.Fatal("a project without repos opens on the add-a-repo line")
	}
	key(m, "k")
	if !m.onProject {
		t.Fatal("up from the add-a-repo line did not reach the Project box")
	}
	key(m, "j")
	if !m.onAddRepo || m.onProject {
		t.Error("down from the Project box did not come back to the add-a-repo line")
	}
}

func TestProjectActionsKeepTheDashboard(t *testing.T) {
	m := newTestDashboard()
	m.opts.Neptuno, m.opts.Root = "echo", t.TempDir()
	m.width, m.height = 140, 40
	key(m, "k")

	cmd := key(m, "u")
	a := m.actions[projectAction]
	if cmd == nil || a == nil || m.actions["postgres"] != a || m.tab != tabLogs {
		t.Fatalf("u on the project: cmd %v, action %+v, tab %d", cmd, a, m.tab)
	}
	drain(t, m, cmd)
	if !reflect.DeepEqual(a.lines, []string{"up --all --detach"}) {
		t.Errorf("u ran %q", a.lines)
	}

	// s asks first, and then names every service, since a bare down would
	// close the session and the dashboard in it.
	if cmd := key(m, "s"); cmd != nil || m.confirm != projectAction {
		t.Fatalf("s did not ask first: %v, confirm %q", cmd, m.confirm)
	}
	if view := m.View(); !strings.Contains(view, "Stop everything?") || !strings.Contains(view, "y stop everything") {
		t.Errorf("no confirmation shown:\n%s", view)
	}
	if cmd := key(m, "n"); cmd != nil || m.message != "nothing stopped" || m.form != nil {
		t.Errorf("another key should cancel: %v, %q", cmd, m.message)
	}
	key(m, "s")
	cmd = key(m, "y")
	drain(t, m, cmd)
	if a := m.actions[projectAction]; !reflect.DeepEqual(a.lines, []string{"down api docs postgres"}) {
		t.Errorf("stopping everything ran %q", a.lines)
	}

	drain(t, m, key(m, "r"))
	if a := m.actions[projectAction]; !reflect.DeepEqual(a.lines, []string{"restart api"}) || m.actions["postgres"] == a {
		t.Errorf("r restarts the running repos only: %q", a.lines)
	}

	if cmd := key(m, "m"); cmd != nil || !strings.Contains(m.message, "no MCP servers") {
		t.Errorf("m without servers: %v, %q", cmd, m.message)
	}
	m.mcp = &orchestrate.MCPSummary{Servers: 1}
	drain(t, m, key(m, "m"))
	if a := m.actions[projectAction]; !reflect.DeepEqual(a.lines, []string{"mcp sync"}) {
		t.Errorf("m ran %q", a.lines)
	}

	if cmd := key(m, "e"); cmd != nil || m.envs != nil || !strings.Contains(m.message, "works on a repo") {
		t.Errorf("e on the project: %v, %q", cmd, m.message)
	}
}

func TestProjectActionsTab(t *testing.T) {
	m := newTestDashboard()
	m.opts.Neptuno, m.opts.Root = "echo", t.TempDir()
	m.width, m.height = 200, 40
	key(m, "k", "enter")
	if m.tab != tabActions || !m.actionsFocus {
		t.Fatalf("enter on the project: tab %d, focus %t", m.tab, m.actionsFocus)
	}
	view := m.View()
	for _, want := range []string{"Actions for the project", "Start every repo and service", "Stop every repo's processes", "Restart every running repo's processes", "the repos declare no MCP servers"} {
		if !strings.Contains(view, want) {
			t.Errorf("actions missing %q:\n%s", want, view)
		}
	}
	cmd := key(m, "enter")
	drain(t, m, cmd)
	if a := m.actions[projectAction]; a == nil || !reflect.DeepEqual(a.lines, []string{"up --all --detach"}) {
		t.Errorf("the first action should start everything: %+v", a)
	}
}

func TestProjectPanelListsMCPServers(t *testing.T) {
	m := newTestDashboard()
	m.rows[0].MCP = []mcp.Server{{Repo: "api", Name: "tools", HostURL: "http://api.localhost/mcp"}}
	m.rows[0].MCPHealth = map[string]mcp.Health{"api-tools": mcp.Up}
	m.mcp = &orchestrate.MCPSummary{Servers: 1, ProjectFileCurrent: false, Desktop: true}
	m.onProject = true
	panel := ansi.Strip(m.projectPanel(80))
	for _, want := range []string{"⇄ MCP         ● api-tools\n", "http://api.localhost/mcp", "✗ Claude Code  .mcp.json is out of date; press m", "✓ Claude desktop\n"} {
		if !strings.Contains(panel, want) {
			t.Errorf("panel missing %q:\n%s", want, panel)
		}
	}
}

func TestProjectBoxLazygitTab(t *testing.T) {
	root := t.TempDir()
	found := true
	lookPath = func(string) (string, error) {
		if found {
			return "/usr/bin/lazygit", nil
		}
		return "", errors.New("not found")
	}
	t.Cleanup(func() { lookPath = defaultLookPath })

	m := newTestDashboard()
	m.opts.Root = root
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	// A repo's Lazygit tab stays on Lazygit, the project's, going up.
	m.tab = tabLazygit
	key(m, "k")
	if !m.onProject {
		t.Fatal("k from the first repo did not go to the Project box")
	}
	if !slices.Contains(m.tabOrder(), tabLazygit) || m.tab != tabLazygit {
		t.Fatalf("Project box tabs %v, on tab %d; want its Lazygit tab", m.tabOrder(), m.tab)
	}

	// Not a git checkout yet: the tab, enter and g say so.
	if view := m.View(); !strings.Contains(view, "not a git checkout") {
		t.Errorf("without .git:\n%s", view)
	}
	if cmd := key(m, "g"); cmd != nil || !strings.Contains(m.message, "not a git checkout") {
		t.Errorf("g without .git: cmd %v, message %q", cmd != nil, m.message)
	}

	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	m.message = ""
	if view := m.View(); !strings.Contains(view, "to open lazygit in the project folder") || !strings.Contains(view, "enter lazygit") {
		t.Errorf("Lazygit tab:\n%s", view)
	}
	if cmd := key(m, "enter"); cmd == nil || m.message != "" {
		t.Errorf("enter on the Lazygit tab: cmd %v, message %q", cmd != nil, m.message)
	}
	// g opens it from the Project box's other tabs too.
	m.tab = tabInfo
	if cmd := key(m, "g"); cmd == nil || m.message != "" {
		t.Errorf("g on the Info tab: cmd %v, message %q", cmd != nil, m.message)
	}
	if !slices.ContainsFunc(m.projectActions(), func(a menuAction) bool { return a.key == "g" && a.note == "" }) {
		t.Errorf("project actions lack lazygit: %+v", m.projectActions())
	}

	found = false
	if text := m.projectLazygitText(); !strings.Contains(text, "brew install lazygit") {
		t.Errorf("without lazygit:\n%s", text)
	}
}

func TestProjectPanelGroups(t *testing.T) {
	m := newTestDashboard()
	m.opts.Root, m.opts.Session = "/p/acme", "neptuno-acme"
	m.hostWarnings = []string{"an old overmind runs"}
	m.rows[0].Processes[1].Status = "exited"
	m.rows[1].ClaudeSince = []time.Time{m.now()}
	want := `acme  ● 2 of 3 running

` + warningMark + `an old overmind runs

◆ Repos       ● api  partial
              ○ docs ` + m.claudeMark(m.rows[1]) + `

◇ Services    ● postgres

⇄ MCP         none; declare them in neptuno.yml under repos.<repo>.mcp

▤ Folder      /p/acme
▸ Session     neptuno-acme
`
	if got := ansi.Strip(m.projectPanel(80)); got != want {
		t.Errorf("panel =\n%s\nwant\n%s", got, want)
	}
}
