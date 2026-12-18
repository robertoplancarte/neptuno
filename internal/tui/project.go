package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/robertoplancarte/neptuno/internal/proxy"
)

// sectionProject is the Project box, which the cursor reaches above the
// Repos list. It is not one of the lists, so it has no rows.
const sectionProject = -2

// projectAction is the key of the project's last action in m.actions, next
// to the services it acts on.
const projectAction = "project:"

// offList says the cursor rests on a box with no rows: the Project box or
// the empty Repos list.
func (m *dashboard) offList() bool { return m.onProject || m.onAddRepo }

// selectProject moves the cursor to the Project box.
func (m *dashboard) selectProject() {
	m.onProject, m.onAddRepo = true, false
}

// leaveProject moves the cursor from the Project box down to the Repos list,
// or its add-a-repo line when it has none.
func (m *dashboard) leaveProject() {
	m.onProject = false
	if !m.hasRepos() {
		m.onAddRepo = true
		return
	}
	m.cursor = 0
	if i, seen := m.lastIn[sectionRepos]; seen && i < m.total() && m.section(i) == sectionRepos {
		m.cursor = i
	}
}

// allNames lists every repo and service, which project-wide actions name
// one by one: `neptuno down` with no names would close the session, and the
// dashboard with it.
func (m *dashboard) allNames() []string {
	names := make([]string, 0, len(m.rows))
	for _, r := range m.rows {
		names = append(names, r.Name)
	}
	return names
}

// projectTargets are what a project action reports to: every repo and
// service's Logs tab, and the project's own.
func (m *dashboard) projectTargets() []string {
	return append(m.allNames(), projectAction)
}

// runningRepos lists the repos whose processes run, which a project-wide
// restart restarts.
func (m *dashboard) runningRepos() []string {
	var names []string
	for _, r := range m.rows {
		if r.Repo && r.Supervised {
			names = append(names, r.Name)
		}
	}
	return names
}

// projectKey handles the keys that act on the whole project while the
// cursor is on the Project box. It reports whether it handled key.
func (m *dashboard) projectKey(key string) (tea.Cmd, bool) {
	if m.confirm == projectAction {
		m.confirm = ""
		switch key {
		case "ctrl+c":
			return tea.Quit, true
		case "y":
			names := m.allNames()
			return m.run("down everything", m.projectTargets(), append([]string{"down"}, names...)...), true
		}
		m.message = "nothing stopped"
		return nil, true
	}
	switch key {
	case "u":
		if len(m.rows) == 0 {
			m.message = "compose.yml has no services yet; press n to add a repo"
			return nil, true
		}
		return m.run("up everything", m.projectTargets(), "up", "--all", "--detach"), true
	case "s":
		if m.runningCount() == 0 {
			m.message = "nothing is running"
			return nil, true
		}
		m.confirm = projectAction
		m.tab = tabInfo
		return nil, true
	case "r":
		repos := m.runningRepos()
		if len(repos) == 0 {
			m.message = "no repo's processes are running; press u to start everything"
			return nil, true
		}
		var cmds [][]string
		for _, r := range repos {
			cmds = append(cmds, []string{"restart", r})
		}
		return m.runAll("restart every repo", append(repos, projectAction), cmds...), true
	case "m":
		if m.mcp == nil || m.mcp.Servers == 0 {
			m.message = "the repos declare no MCP servers; add them to neptuno.yml under repos.<repo>.mcp"
			return nil, true
		}
		return m.run("mcp sync", []string{projectAction}, "mcp", "sync"), true
	case "enter":
		if m.tab == tabActions {
			return nil, false
		}
		if m.tab == tabClaude {
			return m.startClaude(m.claudeSize()), true
		}
		if m.tab == tabLazygit {
			return m.projectLazygit(), true
		}
		m.tab = tabActions
		m.actionsFocus, m.actionCursor = true, 0
		return nil, true
	case "g":
		return m.projectLazygit(), true
	case "e", "v", "b", " ", "x", "a":
		m.message = "that key works on a repo or service; move down to one, or press enter for the project's actions"
		return nil, true
	}
	return nil, false
}

// runningCount is how many repos and services are up.
func (m *dashboard) runningCount() int {
	n := 0
	for _, r := range m.rows {
		if r.Running() {
			n++
		}
	}
	return n
}

// projectActions lists what the keys do to the whole project, for its
// Actions tab.
func (m *dashboard) projectActions() []menuAction {
	var list []menuAction
	add := func(key, label, note string) { list = append(list, menuAction{key, label, note}) }
	note := ""
	if len(m.rows) == 0 {
		note = "compose.yml has no services yet"
	}
	add("u", "Start every repo and service", note)
	note = ""
	if m.runningCount() == 0 {
		note = "nothing is running"
	}
	add("s", "Stop every repo's processes and every container", note)
	note = ""
	if len(m.runningRepos()) == 0 {
		note = "no repo's processes are running"
	}
	add("r", "Restart every running repo's processes", note)
	note = ""
	if m.mcp == nil || m.mcp.Servers == 0 {
		note = "the repos declare no MCP servers"
	}
	add("m", "Write .mcp.json for Claude Code (neptuno mcp sync)", note)
	add("c", "Talk to Claude Code, in the Project box's Claude tab", "")
	add("g", "Open lazygit in the project folder", m.projectLazygitNote())
	add("n", "Add a repo", "")
	add("f", "Refresh and check the MCP servers again", "")
	return list
}

// projectPanel is the right panel's Info tab for the Project box: the
// repos, the services and the MCP servers, and what pressing s would do.
func (m *dashboard) projectPanel() string {
	var lines []string
	add := func(label, value string) {
		lines = append(lines, labelStyle.Render(fmt.Sprintf("%-11s", label))+value)
	}
	lines = append(lines, nameStyle.Render(m.opts.Project))
	if m.confirm == projectAction {
		lines = append(lines, "",
			warnStyle.Render("Stop everything?"),
			"This stops every repo's processes and every container, as",
			"  neptuno down "+strings.Join(m.allNames(), " "),
			"Containers are stopped, not removed, so their data stays. The dashboard",
			"keeps running.",
			"",
			keyStyle.Render("y")+" stops everything · any other key cancels",
			"")
	}
	if m.opts.Root != "" {
		add("Folder", m.opts.Root)
	}
	if m.opts.Session != "" {
		add("Session", m.opts.Session)
	}

	// Names pad to one width, so the states line up in a column.
	nameW := 0
	for _, r := range m.rows {
		nameW = max(nameW, len(r.Name))
	}
	var repos, svcs []string
	repoUp, svcUp := 0, 0
	for _, r := range m.rows {
		state := fmt.Sprintf("%-*s  ", nameW, r.Name) + stateStyle(r).Render(m.stateLabel(r))
		if r.Repo {
			repos = append(repos, state)
			if r.Running() {
				repoUp++
			}
		} else {
			svcs = append(svcs, state)
			if r.Running() {
				svcUp++
			}
		}
	}
	list := func(title string, up int, names []string) {
		lines = append(lines, "")
		if len(names) == 0 {
			add(title, labelStyle.Render("none"))
			return
		}
		add(title, fmt.Sprintf("%d of %d running", up, len(names)))
		for _, n := range names {
			add("", n)
		}
	}
	list("Repos", repoUp, repos)
	list("Services", svcUp, svcs)

	lines = append(lines, "")
	servers := 0
	for _, r := range m.rows {
		for _, srv := range r.MCP {
			label := ""
			if servers == 0 {
				label = "MCP"
			}
			servers++
			url := labelStyle.Render("no Caddyfile site")
			if srv.HostURL != "" {
				url = hyperlink(proxy.Link{URL: srv.HostURL}) + "  " + healthLabel(r, srv.ID())
			}
			add(label, srv.ID()+"  "+url)
		}
	}
	if servers == 0 {
		add("MCP", labelStyle.Render("no repo declares one; add them to neptuno.yml under repos.<repo>.mcp"))
	}
	if s := m.mcp; s != nil && s.Servers > 0 {
		file := okStyle.Render("✓") + " .mcp.json is current"
		if !s.ProjectFileCurrent {
			file = warnStyle.Render("✗") + " .mcp.json is out of date; m writes it"
		}
		desktop := okStyle.Render("✓") + " in Claude desktop"
		if !s.Desktop {
			desktop = warnStyle.Render("✗") + " not in Claude desktop; run neptuno mcp desktop"
		}
		add("", file)
		add("", desktop)
	}
	for _, w := range m.hostWarnings {
		lines = append(lines, warningLine(w))
	}
	lines = append(lines, "",
		labelStyle.Render("u starts everything · s stops everything · r restarts every repo · ] for all actions"))
	return strings.Join(lines, "\n") + "\n"
}

// projectTabText is the Project box's Env tab, which belongs to repos.
func projectTabText(int) string {
	return "Envs belong to repos: move down to one to see its variables."
}

// cursorAt says whether row i shows as the one under the cursor: not while
// the cursor rests on the Project box or the empty Repos list.
func (m *dashboard) cursorAt(i int) bool { return !m.offList() && i == m.cursor }
