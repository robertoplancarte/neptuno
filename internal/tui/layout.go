package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/robertoplancarte/neptuno/internal/env"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
)

// The right-hand panel's tabs.
const (
	tabInfo = iota
	tabEnv
	tabLogs
	tabLazygit
	tabActions
	// tabClaude runs Claude Code in the panel. Only the Project box has it,
	// first, before Info.
	tabClaude
)

var tabNames = []string{"Info", "Env", "Logs", "Lazygit", "Actions", "Claude"}

// tabOrder is the right panel's tabs, left to right, for the box under the
// cursor.
func (m *dashboard) tabOrder() []int {
	if m.onProject {
		return []int{tabClaude, tabInfo, tabEnv, tabLogs, tabLazygit, tabActions}
	}
	return []int{tabInfo, tabEnv, tabLogs, tabLazygit, tabActions}
}

// nextTab moves to the tab step places along, wrapping around.
func (m *dashboard) nextTab(step int) {
	order := m.tabOrder()
	i := slices.Index(order, m.tab)
	if i < 0 {
		i = 0
	}
	m.tab = order[(i+step+len(order))%len(order)]
}

// panelWidths splits the screen between the lists and the right panel.
func panelWidths(width int) (leftW, rightW int) {
	leftW = min(max(width*2/5, 36), 64)
	return leftW, width - leftW
}

var (
	focusColor   = lipgloss.Color("2")
	borderColor  = lipgloss.Color("8")
	titleFocused = lipgloss.NewStyle().Foreground(focusColor).Bold(true)
	keyStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	tabActive    = lipgloss.NewStyle().Foreground(focusColor).Bold(true).Underline(true)
	selectedRow  = lipgloss.NewStyle().Reverse(true)
)

// panelMsg carries the Env or Logs tab's content for a row.
type panelMsg struct {
	key  string
	text string
}

// panelKey names what the right panel's Env or Logs tab shows now, so a
// late answer for another row or tab is dropped.
func (m *dashboard) panelKey() string {
	if t, ok := m.currentTicket(); ok {
		return fmt.Sprintf("ticket:%s:%s:%v", t.Name, t.Branch, t.Change)
	}
	if v, ok := m.currentVolume(); ok {
		return fmt.Sprintf("volume:%s:%t", v.Name, v.Exists)
	}
	r, ok := m.current()
	if !ok || m.tab == tabInfo || m.tab == tabLazygit || m.tab == tabActions || m.tab == tabClaude {
		return ""
	}
	if m.tab == tabLogs {
		// A fetch from before a restart cleared the tab is stale.
		return fmt.Sprintf("%d:%s:%s:%d", m.tab, r.Name, r.Env, m.logsSince[r.Name].UnixNano())
	}
	return fmt.Sprintf("%d:%s:%s", m.tab, r.Name, r.Env)
}

// fetchPanel loads the Env or Logs tab's content off the UI goroutine.
func (m *dashboard) fetchPanel() tea.Cmd {
	key := m.panelKey()
	r, _ := m.current()
	v, onVolume := m.currentVolume()
	switch {
	case key == "":
		return nil
	case m.onTicket:
		t, _ := m.currentTicket()
		look := m.opts.TicketRepos
		return func() tea.Msg { return panelMsg{key, ticketReposText(t, look)} }
	case onVolume:
		if !v.Exists {
			return nil
		}
		inspect := m.opts.InspectVolume
		return func() tea.Msg { return panelMsg{key, volumeDetailText(v, inspect)} }
	case m.tab == tabEnv:
		vars := m.opts.Vars
		return func() tea.Msg { return panelMsg{key, envText(r, vars)} }
	default:
		logs, since := m.opts.Logs, m.logsSince[r.Name]
		return func() tea.Msg { return panelMsg{key, logsText(r, logs, since)} }
	}
}

func envText(r orchestrate.ServiceStatus, vars func(string) ([]env.Var, error)) string {
	if !r.Repo {
		return r.Name + " takes its environment from compose.yml.\nNeptuno manages env files for repos only."
	}
	if vars == nil {
		return ""
	}
	list, err := vars(r.Name)
	if err != nil {
		return errStyle.Render(err.Error())
	}
	if len(list) == 0 {
		return "No variables for " + r.Name + " in " + r.Env + "."
	}
	width := 0
	for _, v := range list {
		width = max(width, len(v.Key)+len(v.Value)+1)
	}
	lines := []string{labelStyle.Render(fmt.Sprintf("%s, env %s (e to switch)", r.Name, r.Env)), ""}
	for _, v := range list {
		pad := strings.Repeat(" ", width-len(v.Key)-len(v.Value)-1)
		lines = append(lines, keyStyle.Render(v.Key)+"="+v.Value+pad+"  "+labelStyle.Render("# "+v.Source))
	}
	return strings.Join(lines, "\n")
}

func logsText(r orchestrate.ServiceStatus, logs func(string, time.Time) (string, error), since time.Time) string {
	if r.Repo && r.RunMode == "host" {
		return r.Name + " runs on the host, outside docker.\nPress enter to open its window, which shows each process's output."
	}
	if logs == nil {
		return ""
	}
	out, err := logs(r.Name, since)
	if err != nil {
		return errStyle.Render(err.Error())
	}
	if strings.TrimSpace(out) == "" {
		return labelStyle.Render("No container output for " + r.Name + " yet.")
	}
	return out
}

// addRepoHelp is the right panel while the cursor is on the empty Repos list.
var addRepoHelp = strings.Join([]string{
	nameStyle.Render("No repos yet"),
	"",
	"Press enter or n to add one. The form asks for:",
	"",
	"  • a name, such as api",
	"  • a git URL to clone, or none for a new app",
	"  • a stack, such as rails or node",
	"  • the stack's options, defaults ticked",
	"",
	labelStyle.Render("It runs neptuno add, as in a terminal."),
}, "\n")

// layoutView is the dashboard in panels: the project, repos and services on
// the left, a tabbed panel for the row under the cursor on the right, and the
// keys along the bottom.
func (m *dashboard) layoutView() string {
	width, height := m.width, m.height
	leftW, rightW := panelWidths(width)
	bodyH := height - 1
	m.hits = mouseMap{leftW: leftW, rightW: rightW, bodyH: bodyH, shown: map[int]*[]int{}}

	var repos, svcs []int
	for i, r := range m.rows {
		if r.Repo {
			repos = append(repos, i)
		} else {
			svcs = append(svcs, i)
		}
	}
	projectLines := wrapWarnings(m.projectLines(), leftW-2)
	if len(projectLines) > 8 {
		projectLines = append(projectLines[:7], warnStyle.Render("… neptuno status lists them all"))
	}
	projectH := len(projectLines) + 2
	rest := bodyH - projectH
	ticketsH := 0
	if m.showTickets() {
		ticketsH = min(max(len(m.tickets), 1)+2, max(3, rest/4))
		if m.onTicket {
			ticketsH = min(max(len(m.tickets), 1)+2, max(3, rest/2))
		}
		rest -= ticketsH
	}
	focus := m.focusSection()
	// With the Project box focused, the Repos list takes the spare room.
	grow := max(focus, sectionRepos)
	counts := []int{len(repos), len(svcs), len(m.volumes)}
	if m.showTraces() {
		counts = append(counts, len(m.traceItems()))
	}
	// The focused list takes the room the others don't need.
	heights := make([]int, len(counts))
	used := 0
	for s, n := range counts {
		if s != grow {
			heights[s] = min(max(n+2, 3), max(3, rest/(len(counts)+1)))
			used += heights[s]
		}
	}
	heights[grow] = rest - used
	m.hits.boxes = []int{projectH}
	if ticketsH > 0 {
		m.hits.boxes = append(m.hits.boxes, ticketsH)
	}
	m.hits.boxes = append(m.hits.boxes, heights...)

	boxes := []string{
		box("Project", projectLines, leftW, projectH, focus == sectionProject),
		box(fmt.Sprintf("Repos %d", len(repos))+m.searchTitle(sectionRepos), m.repoLines(repos, heights[0]-2, leftW-2), leftW, heights[0], focus == sectionRepos),
		box(fmt.Sprintf("Services %d", len(svcs))+m.searchTitle(sectionServices), m.listLines(svcs, heights[1]-2, leftW-2), leftW, heights[1], focus == sectionServices),
		box(fmt.Sprintf("Volumes %d", len(m.volumes))+m.searchTitle(sectionVolumes), m.volumeLines(heights[2]-2, leftW-2), leftW, heights[2], focus == sectionVolumes),
	}
	if ticketsH > 0 {
		boxes = slices.Insert(boxes, 1, box(fmt.Sprintf("Tickets %d", len(m.tickets)), m.ticketLines(ticketsH-2, leftW-2), leftW, ticketsH, focus == sectionTickets))
	}
	if len(counts) > sectionTraces {
		boxes = append(boxes, box(fmt.Sprintf("Project Integration Tests %d", len(m.recordings))+m.searchTitle(sectionTraces), m.traceLines(heights[sectionTraces]-2, leftW-2), leftW, heights[sectionTraces], focus == sectionTraces))
	}
	left := lipgloss.JoinVertical(lipgloss.Left, boxes...)
	title := m.tabTitle()
	if m.onTicket {
		title = m.ticketTitle()
	} else if v, ok := m.currentVolume(); ok {
		title = m.volumeTitle(v)
	} else if _, ok := m.currentTrace(); ok {
		title = m.traceTitle()
	} else if _, ok := m.currentTraceFolder(); ok {
		title = m.traceTitle()
	}
	m.hits.tabs = m.tabHits(title, leftW)
	right := box(title, m.rightLines(bodyH-2, rightW-2), rightW, bodyH, false)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, right) + "\n" + m.keyBar(width)
}

func (m *dashboard) projectLines() []string {
	running := 0
	for _, r := range m.rows {
		if r.Running() {
			running++
		}
	}
	line := nameStyle.Render(m.opts.Project) + labelStyle.Render(fmt.Sprintf("  %d/%d up", running, len(m.rows)))
	updated := "loading…"
	if !m.updated.IsZero() {
		updated = "updated " + m.updated.Format("15:04:05")
	}
	lines := []string{line, labelStyle.Render(m.opts.Session + " · " + updated)}
	if l := m.mcpLine(); l != "" {
		lines = append(lines, l)
	}
	for _, w := range m.hostWarnings {
		lines = append(lines, warningLine(w))
	}
	return lines
}

// mcpLine says where the project's MCP servers are set up: in .mcp.json for
// Claude in the project folder, and in Claude desktop.
func (m *dashboard) mcpLine() string {
	s := m.mcp
	if s == nil || s.Servers == 0 {
		return ""
	}
	mark := func(ok bool, yes, no string) string {
		if ok {
			return okStyle.Render("✓") + " " + yes
		}
		return warnStyle.Render("✗") + " " + no
	}
	return fmt.Sprintf("MCP %d · %s · %s", s.Servers,
		mark(s.ProjectFileCurrent, ".mcp.json", ".mcp.json (neptuno mcp sync)"),
		mark(s.Desktop, "desktop", "desktop (neptuno mcp desktop)"))
}

// repoLines renders the Repos list. Empty, it offers to add a repo, and the
// cursor can rest on that line.
func (m *dashboard) repoLines(idx []int, height, width int) []string {
	if len(idx) > 0 {
		return m.listLines(idx, height, width)
	}
	if !m.onAddRepo {
		return []string{labelStyle.Render("none yet; press n to add one")}
	}
	plain := ansi.Truncate("  "+addRepoLine, width, "…")
	return []string{selectedRow.Render(plain + strings.Repeat(" ", max(0, width-lipgloss.Width(plain))))}
}

// listLines renders the rows at idx, scrolled so the cursor shows.
func (m *dashboard) listLines(idx []int, height, width int) []string {
	if len(idx) == 0 {
		return []string{labelStyle.Render("none")}
	}
	cells := make([][]string, len(idx))
	for j, i := range idx {
		cells[j] = m.listCells(m.rows[i])
	}
	widths := columnWidths(cells)
	start := 0
	for j, i := range idx {
		if i == m.cursor && j >= height {
			start = j - height + 1
		}
	}
	var lines []string
	shown := m.shownRows(m.section(idx[0]))
	for j := start; j < len(idx) && len(lines) < height; j++ {
		r := m.rows[idx[j]]
		*shown = append(*shown, idx[j])
		c := append([]string(nil), cells[j]...)
		mark := " "
		if m.selected[r.Name] {
			mark = "✓"
		}
		plain := mark + " " + formatRow(c, widths)
		if m.cursorAt(idx[j]) {
			plain = ansi.Truncate(plain, width, "…")
			lines = append(lines, selectedRow.Render(plain+strings.Repeat(" ", max(0, width-lipgloss.Width(plain)))))
			continue
		}
		// Color the state dot and word after padding, so columns line up.
		line := strings.Replace(plain, c[1], stateStyle(r).Render(c[1]), 1)
		lines = append(lines, colorClaude(line, r))
	}
	return lines
}

// volumeLines renders the Volumes list, scrolled so the cursor shows.
func (m *dashboard) volumeLines(height, width int) []string {
	switch {
	case m.volumesErr != nil:
		return []string{errStyle.Render(m.volumesErr.Error())}
	case len(m.volumes) == 0:
		return []string{labelStyle.Render("none")}
	}
	cells := make([][]string, len(m.volumes))
	for i, v := range m.volumes {
		cells[i] = m.volumeCells(v)
	}
	widths := columnWidths(cells)
	start := 0
	if j := m.cursor - len(m.rows); j >= height {
		start = j - height + 1
	}
	var lines []string
	shown := m.shownRows(sectionVolumes)
	for j := start; j < len(cells) && len(lines) < height; j++ {
		*shown = append(*shown, len(m.rows)+j)
		plain := "  " + formatRow(cells[j], widths)
		if m.cursorAt(len(m.rows) + j) {
			plain = ansi.Truncate(plain, width, "…")
			lines = append(lines, selectedRow.Render(plain+strings.Repeat(" ", max(0, width-lipgloss.Width(plain)))))
			continue
		}
		state := cells[j][1]
		lines = append(lines, strings.Replace(plain, state, volumeStyleFor(state)(state), 1))
	}
	return lines
}

// listCells is a row's columns in the left panels.
func (m *dashboard) listCells(r orchestrate.ServiceStatus) []string {
	cells := []string{m.withClaude(r.Name, r), m.stateLabel(r)}
	if !r.Repo {
		return append(cells, strings.Join(r.Ports, " "))
	}
	git := "-"
	if g := r.Git; g != nil {
		git = g.Branch + " " + g.Commit
		if g.Dirty {
			git += "*"
		}
		if !g.Date.IsZero() {
			git += " " + strings.TrimSuffix(relative(m.now().Sub(g.Date)), " ago")
		}
	}
	return append(cells, git, r.Env)
}

func (m *dashboard) tabTitle() string {
	var parts []string
	for _, i := range m.tabOrder() {
		name := tabNames[i]
		if i == tabClaude && m.claudeHasKeys() {
			name += " (" + claudeRelease + " to leave)"
		}
		if i == m.tab {
			parts = append(parts, tabActive.Render(name))
		} else {
			parts = append(parts, labelStyle.Render(name))
		}
	}
	return strings.Join(parts, labelStyle.Render(" │ "))
}

// rightLines is the right panel's content: the env chooser when open, else
// the active tab, scrolled.
func (m *dashboard) rightLines(height, width int) []string {
	var text, margin string
	if m.tab == tabInfo && m.form == nil && m.ticketForm == nil && m.envs == nil && m.menu == nil && m.historyOpen == nil {
		margin = " "
		width -= 2
	}
	isDetails := false
	r, ok := m.current()
	v, onVolume := m.currentVolume()
	tr, onTrace := m.currentTrace()
	folder, onFolder := m.currentTraceFolder()
	switch {
	case m.claudeShown():
		if m.claudeTab != nil && !m.claudeTab.exited() {
			// Claude's screen is already the panel's size.
			m.scroll = 0
			lines := strings.Split(m.claudePanel(width, height), "\n")
			for i, l := range lines {
				lines[i] = ansi.Truncate(l, width, "")
			}
			return lines
		}
		text = m.claudePanel(width, height)
	case m.form != nil:
		text = m.formView()
	case m.ticketForm != nil:
		text = m.ticketFormView(height)
	case m.ask != nil:
		text = m.askView(width)
	case m.envs != nil:
		text = m.envView()
	case m.menu != nil:
		text = m.menuView()
	case m.historyOpen != nil:
		text = m.historyPanel(width)
	case m.tab == tabActions && m.confirm == "":
		text = m.actionsView()
	case m.onTicket && len(m.tickets) == 0:
		text = newTicketHelp
	case m.onTicket:
		t, _ := m.currentTicket()
		text = m.ticketPanel(t, width)
	case onVolume:
		text = m.volumePanel(v, width)
	case onTrace:
		text = m.tracePanel(tr, width)
	case onFolder:
		text = m.folderPanel(folder, width)
	case m.onProject && m.tab == tabInfo:
		text = m.projectPanel(width)
		isDetails = m.confirm == ""
	case m.onProject && m.tab == tabLazygit:
		text = m.projectLazygitText()
	case m.onProject && m.tab == tabLogs:
		text = m.logsPanel(projectAction, labelStyle.Render("No project-wide action yet: u, s and r here act on every repo and service."))
	case m.onProject:
		text = projectTabText(m.tab)
	case m.onAddRepo:
		text = addRepoHelp
	case !ok:
		text = "compose.yml has no services yet; press n to add a repo."
	case m.tab == tabInfo:
		text = m.details(r, width)
		isDetails = true
	case m.tab == tabLazygit:
		text = m.lazygitText(r)
	case m.panel.key != m.panelKey():
		text = labelStyle.Render("Loading…")
		if m.tab == tabLogs {
			text = m.logsPanel(r.Name, text)
		}
	case m.tab == tabLogs:
		text = m.logsPanel(r.Name, m.panel.text)
	default:
		text = m.panel.text
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if m.tab == tabInfo {
		lines = wrapWarnings(lines, width)
	}
	if isDetails && len(lines) > height {
		lines = dropBlank(lines)
	}
	// Logs follow the end, like tail -f, unless scrolled up.
	if m.tab == tabLogs && m.envs == nil && m.menu == nil && m.form == nil && (ok || m.onProject) {
		end := max(0, len(lines)-height-m.scroll)
		m.scroll = min(m.scroll, max(0, len(lines)-height))
		lines = lines[end:]
	} else {
		m.scroll = min(m.scroll, max(0, len(lines)-height))
		lines = lines[m.scroll:]
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, l := range lines {
		lines[i] = margin + ansi.Truncate(strings.ReplaceAll(l, "\t", "    "), width, "…")
	}
	return lines
}

func (m *dashboard) keyBar(width int) string {
	keys := [][2]string{{"enter", "open"}, {"u", "up"}, {"s", "stop"}, {"r", "restart"}, {"b", "rebuild"}, {"e", "env"},
		{"c", "claude"}, {"g", "lazygit"}, {"v", "editor"}, {"m", "mcp"}, {"n", "add repo"}, {"t", "new ticket"}, {"/", "search"}, {"space", "select"}, {"← →", "list"}, {"[ ]", "tab"}, {"q", "quit"}}
	if m.tab == tabActions {
		keys[0] = [2]string{"enter", "choose action"}
	} else if r, ok := m.current(); ok && r.Repo && m.tab == tabLazygit && !m.onAddRepo {
		keys[0] = [2]string{"enter", "lazygit"}
	} else if m.onAddRepo {
		keys = [][2]string{{"enter", "add a repo"}, {"↓ →", "services"}, {"[ ]", "tab"}, {"c", "claude"}, {"f", "refresh"}, {"q", "quit"}}
	}
	if m.onProject {
		keys = [][2]string{{"enter", "project actions"}, {"u", "up all"}, {"s", "stop all"}, {"r", "restart repos"}, {"m", "mcp sync"},
			{"c", "claude"}, {"g", "lazygit"}, {"n", "add repo"}, {"↓", "repos"}, {"[ ]", "tab"}, {"f", "refresh"}, {"q", "quit"}}
		if m.tab == tabActions {
			keys[0] = [2]string{"enter", "choose action"}
		}
		if m.tab == tabLazygit {
			keys[0] = [2]string{"enter", "lazygit"}
		}
		if m.tab == tabClaude {
			keys[0] = [2]string{"enter", "talk to Claude"}
		}
		if m.claudeHasKeys() {
			keys = [][2]string{{claudeRelease + " / click outside", "back to the dashboard"}, {"other keys", "go to Claude Code"}}
		}
		if m.confirm == projectAction {
			keys = [][2]string{{"y", "stop everything"}, {"any other key", "cancels"}}
		}
	}
	if m.envs != nil {
		keys = [][2]string{{"↑↓", "choose"}, {"enter", "switch"}, {"esc", "cancel"}}
	}
	if m.menu != nil {
		keys = [][2]string{{"↑↓", "choose"}, {"enter", "do it"}, {"esc", "cancel"}}
	}

	if m.onTicket {
		keys = [][2]string{{"enter", "switch"}, {"u", "up"}, {"s", "stop"}, {"e", "edit"}, {"p", "PRs"}, {"d", "close"}, {"t", "new ticket"}, {"← →", "list"}, {"[ ]", "tab"}, {"f", "refresh"}, {"q", "quit"}}
		if len(m.tickets) == 0 {
			keys = [][2]string{{"enter", "new ticket"}, {"← →", "list"}, {"[ ]", "tab"}, {"f", "refresh"}, {"q", "quit"}}
		}
		if m.tab == tabActions {
			keys[0] = [2]string{"enter", "choose action"}
		}
	}
	if m.ask != nil {
		keys = [][2]string{{"y", "go ahead"}, {"any other key", "cancels"}}
		if m.ask.loading {
			keys = [][2]string{{"esc", "cancel"}}
		}
	}
	if _, ok := m.currentVolume(); ok && m.envs == nil && m.menu == nil {
		keys = [][2]string{{"enter", "clear volume"}, {"↑↓", "move"}, {"← →", "list"}, {"[ ]", "tab"}, {"n", "add repo"}, {"f", "refresh"}, {"q", "quit"}}
		if m.tab == tabActions {
			keys[0] = [2]string{"enter", "choose action"}
		}
		if m.confirm != "" {
			keys = [][2]string{{"y", "delete it"}, {"any other key", "cancels"}}
		}
	}
	if _, ok := m.currentTrace(); ok && m.envs == nil && m.menu == nil {
		keys = [][2]string{{"enter", "open in Trace Viewer"}, {"r", "run again"}, {"d", "delete"}, {"y", "copy link"}, {"↑↓", "move"}, {"← →", "list"}, {"[ ]", "tab"}, {"f", "refresh"}, {"q", "quit"}}
		if m.tab == tabActions {
			keys[0] = [2]string{"enter", "choose action"}
		}
		if strings.HasPrefix(m.confirm, "delete:") {
			keys = [][2]string{{"y", "delete it"}, {"any other key", "cancels"}}
		}
	}
	if _, ok := m.currentTraceFolder(); ok && m.envs == nil && m.menu == nil {
		keys = [][2]string{{"enter", "open/close folder"}, {"r", "run again"}, {"d", "delete"}, {"↑↓", "move"}, {"← →", "list"}, {"[ ]", "tab"}, {"f", "refresh"}, {"q", "quit"}}
		if m.tab == tabActions {
			keys[0] = [2]string{"enter", "choose action"}
		}
		if strings.HasPrefix(m.confirm, "delete:") {
			keys = [][2]string{{"y", "delete it"}, {"any other key", "cancels"}}
		}
	}
	if m.actionsFocus {
		keys = [][2]string{{"↑↓", "choose"}, {"enter", "run it"}, {"esc", "back"}, {"other keys", "work as usual"}}
	}
	if m.historyOpen != nil {
		keys = [][2]string{{"↑↓", "choose run"}, {"enter", "replay it"}, {"y", "copy link"}, {"esc", "back"}}
	}
	if m.searchActive() && m.envs == nil && m.menu == nil && !m.actionsFocus && m.confirm == "" {
		// n and N move between matches now, so n doesn't add a repo.
		keys = slices.DeleteFunc(keys, func(k [2]string) bool { return k[0] == "n" })
		keys = append([][2]string{{"n N", "next / prev match"}, {"esc", "end search"}}, keys...)
	}
	if m.search != nil && m.search.typing {
		keys = [][2]string{{"enter", "confirm"}, {"esc", "cancel"}}
	}
	if m.ticketForm != nil {
		keys = [][2]string{{"↑↓", "field"}, {"space", "change it"}, {"enter", "next / save"}, {"esc", "cancel"}}
		if m.ticketForm.sent != "" {
			keys = [][2]string{{"esc", "hide"}}
		}
	}
	if m.form != nil {
		keys = [][2]string{{"↑↓", "field"}, {"← →", "stack"}, {"space", "toggle"}, {"enter", "next / add"}, {"esc", "cancel"}}
		if m.form.added != "" {
			keys = [][2]string{{"esc", "hide"}}
		}
	}
	var parts []string
	for _, k := range keys {
		parts = append(parts, keyStyle.Render(k[0])+" "+k[1])
	}
	bar := strings.Join(parts, labelStyle.Render(" | "))
	if p := m.searchPrompt(); p != "" {
		bar = p + labelStyle.Render("  ·  ") + bar
	}
	if m.message != "" {
		bar = m.message + labelStyle.Render("  ·  ") + bar
	}
	return ansi.Truncate(bar, width, "…")
}

// box draws a rounded border around lines, with title in the top edge, at
// exactly w by h cells. A focused box has a colored border and title.
func box(title string, lines []string, w, h int, focused bool) string {
	if w < 4 || h < 2 {
		return ""
	}
	border := lipgloss.NewStyle().Foreground(borderColor)
	t := title
	if focused {
		border = lipgloss.NewStyle().Foreground(focusColor)
		if !strings.Contains(title, "\x1b") {
			t = titleFocused.Render(title)
		}
	}
	t = ansi.Truncate(" "+t+" ", w-4, "…")
	var b strings.Builder
	b.WriteString(border.Render("╭─") + t + border.Render(strings.Repeat("─", max(0, w-3-lipgloss.Width(t)))+"╮") + "\n")
	for i := 0; i < h-2; i++ {
		var l string
		if i < len(lines) {
			l = ansi.Truncate(lines[i], w-2, "…")
		}
		b.WriteString(border.Render("│") + l + strings.Repeat(" ", max(0, w-2-lipgloss.Width(l))) + border.Render("│") + "\n")
	}
	b.WriteString(border.Render("╰" + strings.Repeat("─", w-2) + "╯"))
	return b.String()
}
