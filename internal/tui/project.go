package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/robertoplancarte/neptuno/internal/proxy"
)

// sectionProject is the Project box, which the cursor reaches above the
// Repos list. It is not one of the lists, so it has no rows.
const sectionProject = -2

// projectAction is the key of the project's last action in m.actions, next
// to the services it acts on.
const projectAction = "project:"

// offList says the cursor is on none of the lists' rows: on the Project or
// Tickets box or
// the empty Repos list.
func (m *dashboard) offList() bool { return m.onProject || m.onAddRepo || m.onTicket }

// selectProject moves the cursor to the Project box.
func (m *dashboard) selectProject() {
	m.onProject, m.onAddRepo, m.onTicket = true, false, false
}

// leaveProject moves the cursor from the Project box down to the tickets, or
// the Repos list.
func (m *dashboard) leaveProject() {
	if m.showTickets() {
		m.selectTickets()
		m.ticketCursor = 0
		return
	}
	m.toRepos()
}

// toRepos moves the cursor to the Repos list, or its add-a-repo line when it
// has none.
func (m *dashboard) toRepos() {
	m.onProject, m.onTicket = false, false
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

// projectPanel is the right panel's Info tab for the Project box, for a
// panel of width columns: the repos, the services and the MCP servers, in
// groups like a row's details, and what pressing s would do.
func (m *dashboard) projectPanel(width int) string {
	l := &infoLines{width: width}

	head := nameStyle.Render(m.opts.Project)
	if n := len(m.rows); n > 0 {
		head += "  " + upCount(m.runningCount(), n)
	}
	l.line(head)

	if m.confirm == projectAction {
		l.group()
		for _, s := range []string{
			warnStyle.Render("Stop everything?"),
			"This stops every repo's processes and every container, as",
			"  neptuno down " + strings.Join(m.allNames(), " "),
			"Containers are stopped, not removed, so their data stays. The dashboard",
			"keeps running.",
			"",
			keyStyle.Render("y") + " stops everything · any other key cancels",
		} {
			l.line(s)
		}
	}

	l.group()
	for _, w := range m.hostWarnings {
		l.line(warningLine(w))
	}

	var repos, svcs []orchestrate.ServiceStatus
	for _, r := range m.rows {
		if r.Repo {
			repos = append(repos, r)
		} else {
			svcs = append(svcs, r)
		}
	}
	m.projectRows(l, titleRepos, repos, "none yet; press n to add one")
	m.projectRows(l, titleServices, svcs, "none")

	l.group()
	m.projectMCP(l)

	l.group()
	if m.opts.Root != "" {
		l.add(titleFolder, m.opts.Root)
	}
	if m.opts.Session != "" {
		l.add(titleSession, m.opts.Session)
	}
	return strings.Join(l.lines, "\n") + "\n"
}

// upCount says how many of n are running, green when all are.
func upCount(up, n int) string {
	text := fmt.Sprintf("%d of %d running", up, n)
	switch up {
	case 0:
		return labelStyle.Render("○ " + text)
	case n:
		return okStyle.Render("● " + text)
	}
	return warnStyle.Render("●") + " " + text
}

// projectRows adds a group with a line for each of rows, or none.
func (m *dashboard) projectRows(l *infoLines, title string, rows []orchestrate.ServiceStatus, none string) {
	l.group()
	if len(rows) == 0 {
		l.add(title, labelStyle.Render(none))
	}
	for _, r := range rows {
		l.add(title, m.projectRow(r))
		title = ""
	}
}

// projectRow is a repo or service with a dot for its state, which is
// spelled out unless it simply runs or is stopped.
func (m *dashboard) projectRow(r orchestrate.ServiceStatus) string {
	label, state := m.stateLabel(r), r.State()
	dot, word, _ := strings.Cut(label, " ")
	line := stateStyle(r).Render(dot) + " " + colorClaude(m.withClaude(r.Name, r), r)
	if state == "running" {
		return line
	}
	if state == "stopped" {
		return stateStyle(r).Render(dot) + " " + colorClaude(m.withClaude(labelStyle.Render(r.Name), r), r)
	}
	return line + "  " + stateStyle(r).Render(word)
}

// projectMCP adds the MCP servers the repos declare, and where they are set
// up.
func (m *dashboard) projectMCP(l *infoLines) {
	title := titleMCP
	for _, r := range m.rows {
		for _, srv := range r.MCP {
			if srv.HostURL == "" {
				l.add(title, srv.ID()+"  "+labelStyle.Render("no Caddyfile site"))
			} else {
				l.add(title, serverLabel(r, srv.ID()))
				l.add("", "  "+hyperlink(proxy.Link{URL: srv.HostURL}))
			}
			title = ""
		}
	}
	if title != "" {
		l.text(title, "none; declare them in neptuno.yml under repos.<repo>.mcp")
	}
	s := m.mcp
	if s == nil || s.Servers == 0 {
		return
	}
	title = titleClients
	mark := func(ok bool, name, fix string) {
		if ok {
			l.add(title, okStyle.Render("✓")+" "+name)
		} else {
			l.add(title, warnStyle.Render("✗")+" "+name+"  "+warnStyle.Render(fix))
		}
		title = ""
	}
	l.group()
	mark(s.ProjectFileCurrent, "Claude Code", ".mcp.json is out of date; press m")
	mark(s.Desktop, "Claude desktop", "not set up; run neptuno mcp desktop")
}

// projectTabText is the Project box's Env tab, which belongs to repos.
func projectTabText(int) string {
	return "Envs belong to repos: move down to one to see its variables."
}

// cursorAt says whether row i shows as the one under the cursor: not while
// the cursor rests on the Project box or the empty Repos list.
func (m *dashboard) cursorAt(i int) bool { return !m.offList() && i == m.cursor }
