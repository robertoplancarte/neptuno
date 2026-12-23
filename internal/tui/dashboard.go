package tui

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/robertoplancarte/neptuno/internal/env"
	"github.com/robertoplancarte/neptuno/internal/mcp"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/robertoplancarte/neptuno/internal/procfile"
	"github.com/robertoplancarte/neptuno/internal/proxy"
	"github.com/robertoplancarte/neptuno/internal/stacks"
	"github.com/robertoplancarte/neptuno/internal/ticket"
)

// DashboardOptions configures the dashboard.
type DashboardOptions struct {
	// Project is the project's name and Root its folder.
	Project, Root string
	// Session is the project's session in its multiplexer, Mux.
	Session string
	// Mux holds the session. Nil is tmux.
	Mux orchestrate.Multiplexer
	// Neptuno is the neptuno binary, which runs the dashboard's actions.
	Neptuno string
	// Status reports every repo and service. It runs off the UI goroutine.
	Status func() []orchestrate.ServiceStatus
	// Refresh is how often Status runs. Zero means every two seconds.
	Refresh time.Duration
	// ProbeMCP asks the next Status to probe every MCP server again, rather
	// than show what a recent probe found: the dashboard calls it when the
	// user refreshes and when an action ends. Nil does nothing.
	ProbeMCP func()
	// Vars resolves a repo's env, for the Env tab.
	Vars func(repo string) ([]env.Var, error)
	// Logs returns a service's recent container output, for the Logs tab:
	// only what it printed since since, when that is set.
	Logs func(name string, since time.Time) (string, error)
	// MCP reports how far the project's MCP servers are set up, for the
	// project panel. It runs off the UI goroutine.
	MCP func() orchestrate.MCPSummary
	// Volumes lists the project's named volumes, for the Volumes list. It
	// runs off the UI goroutine.
	Volumes func() ([]orchestrate.Volume, error)
	// InspectVolume looks inside a volume, for its panel.
	InspectVolume func(orchestrate.Volume) (orchestrate.VolumeDetail, error)
	// Tickets lists the project's tickets, for the Tickets list, and
	// TicketRepos looks at the repos of one, for its panel. PlanTicket says
	// what switching to one would do, or leaving the active one for "". They
	// run off the UI goroutine. Without Tickets there is no such list.
	Tickets     func() ([]orchestrate.TicketInfo, error)
	TicketRepos func(ticket.Ticket) []orchestrate.TicketRepo
	PlanTicket  func(name string) (orchestrate.TicketPlan, error)
	// PlanTicketPRs says which pull requests a ticket would open. It asks
	// GitHub, off the UI goroutine.
	PlanTicketPRs func(name string) (orchestrate.TicketPRPlan, error)
	// Copy puts text on the clipboard. Nil uses tmux's buffer inside tmux,
	// else pbcopy, wl-copy or xclip, else an OSC 52 escape.
	Copy func(text string) error
	// Exec runs a command in the project folder, for the MCP menu's
	// `claude mcp add`. Nil runs it for real.
	Exec func(name string, args ...string) (string, error)
	// Stacks lists the stacks the add-repo form offers.
	Stacks func() ([]*stacks.Stack, error)
	// HostWarnings reports overmind daemons an older neptuno left
	// running, for the project panel. It runs off the UI goroutine.
	HostWarnings func() []string
	// Traces lists the traces in the recordings `neptuno record` keeps, for
	// the Project Integration Tests list. It runs off the UI goroutine.
	Traces func() ([]orchestrate.Trace, error)
	// Recordings lists the recordings themselves, for their folders'
	// panels. It runs off the UI goroutine. Nil lists none.
	Recordings func() ([]orchestrate.Recording, error)
	// RecordingsServed reports whether the playwright service's Trace
	// Viewer serves recordings. Nil says it does.
	RecordingsServed func() bool
	// History lists the tests' past runs, newest first, for their
	// history. It runs off the UI goroutine. Nil lists none.
	History func() ([]orchestrate.Trace, error)
	// CommitsBetween lists a repo's commits from one SHA to another, for a
	// test's history. Nil lists none.
	CommitsBetween func(repo, from, to string) ([]string, error)
	// OpenURL opens a link in the browser. Nil uses open, or xdg-open.
	OpenURL func(url string) error
	// StartClaude opens the dashboard on the Project box's Claude tab,
	// running Claude Code with the keyboard, when claude is installed.
	StartClaude bool
	// ClaudeArgs go to claude when the Claude tab starts it the first time.
	ClaudeArgs []string
	// ClaudeSettings is the --settings JSON claude starts with, which has it
	// report the repos its subagents work in. Empty passes none.
	ClaudeSettings string
}

type (
	statusMsg []orchestrate.ServiceStatus
	mcpMsg    orchestrate.MCPSummary
	hostMsg   []string
	tickMsg   struct{}
	spinMsg   struct{}
	doneMsg   struct {
		action string
		err    error
	}
)

type dashboard struct {
	opts     DashboardOptions
	rows     []orchestrate.ServiceStatus
	loaded   bool
	loading  bool
	updated  time.Time
	cursor   int
	selected map[string]bool
	width    int
	height   int
	message  string
	// tab is the right panel's tab, scroll how far it is scrolled, and
	// panel the Env or Logs content last loaded.
	tab    int
	scroll int
	panel  panelMsg
	// claudeTab is Claude Code in the Project box's Claude tab, once started;
	// claudeFocus says it has the keyboard, and claudeErr how it exited.
	claudeTab   *claudeTerm
	claudeFocus bool
	claudeErr   error
	// claudePending starts Claude once the window's size is known.
	claudePending bool
	// lastIn remembers the cursor in each left-hand list, by section, for
	// tab.
	now func() time.Time
	// envs is the open env chooser, or nil.
	envs *envChooser
	// menu is the open MCP menu, or nil.
	menu *mcpMenu
	// mcp is the project's MCP setup, once loaded.
	mcp *orchestrate.MCPSummary
	// hostWarnings are the overmind daemons an older neptuno left running.
	hostWarnings []string
	lastIn       map[int]int
	// actions holds each service's last background action, and nextAction
	// numbers them.
	actions    map[string]*action
	nextAction int
	// logsSince is when each service last started or restarted from here;
	// its Logs tab shows only container output from then on.
	logsSince map[string]time.Time
	// volumes are the project's named volumes once loaded, which the
	// cursor reaches after the services, and confirm the one waiting for a
	// y to be cleared.
	volumes    []orchestrate.Volume
	volumesErr error
	confirm    string
	// traces are the Playwright traces once loaded, which the cursor
	// reaches after the volumes while a repo uses Playwright.
	traces    []orchestrate.Trace
	tracesErr error
	// recordings are the recordings by name, and recordingsServed whether
	// the Trace Viewer opens their traces.
	recordings       map[string]orchestrate.Recording
	recordingsServed bool
	// history is the tests' past runs, newest first, and historyOpen a
	// test's history open in the right panel, or nil.
	history     []orchestrate.Trace
	historyOpen *historyView
	// collapsed are the Traces list's folders that enter closed, by
	// folderKey.
	collapsed map[string]bool
	// form is the open add-repo form, or nil, and focus a repo just added
	// that the cursor moves to once the status lists it.
	form  *addForm
	focus string
	// actionsFocus says the Actions tab's list has the cursor, at
	// actionCursor.
	actionsFocus bool
	actionCursor int
	// onAddRepo says the cursor is on the empty Repos list, whose one line
	// adds a repo, rather than on m.cursor's row.
	onAddRepo bool
	// onProject says the cursor is on the Project box, whose keys act on
	// the whole project.
	onProject bool
	// tickets are the project's tickets once loaded, and ticketCursor the
	// one the cursor is on while onTicket is set. focusTicket is one just
	// saved, which the cursor moves to once it is listed.
	tickets      []orchestrate.TicketInfo
	ticketsErr   error
	onTicket     bool
	ticketCursor int
	focusTicket  string
	// ticketForm is the open ticket form, and ask the open question before
	// a switch, or nil.
	ticketForm *ticketForm
	ask        *ticketAsk
	// spinning is true while a spinner tick is on its way, which keeps the
	// busy rows' spinners turning between refreshes.
	spinning bool
	// search is the vim-style search in a left-hand list, or nil.
	search *listSearch
	// hits is where the last frame drew what, for mouse clicks.
	hits mouseMap
}

// envChooser picks the configuration a repo runs with.
type envChooser struct {
	row    orchestrate.ServiceStatus
	cursor int
}

var (
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	nameStyle  = lipgloss.NewStyle().Bold(true)
	labelStyle = lipgloss.NewStyle().Faint(true)
	linkStyle  = lipgloss.NewStyle().Underline(true)
	busyStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
)

// spinnerFrames turn next to a service that is pulling, building or
// starting, so it shows work under way even while its output is quiet.
var spinnerFrames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

const spinInterval = 120 * time.Millisecond

// claudeStyle is Claude's orange.
var claudeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("173"))

// claudeIcon marks a repo Claude is working in, and claudeFrames are how it
// turns, as Claude Code's own does.
const claudeIcon = "✻"

var claudeFrames = []rune("✢✶✻✽✻✶")

// claudeMark is the icon after a repo's name while Claude's subagents work
// in it, with how many when there are several, or "".
func (m *dashboard) claudeMark(r orchestrate.ServiceStatus) string {
	n := len(r.ClaudeSince)
	if n == 0 {
		return ""
	}
	mark := claudeIcon
	// `neptuno status`, printed once, gets a still one.
	if m.opts.Status != nil {
		i := m.now().UnixMilli() / (2 * spinInterval.Milliseconds())
		mark = string(claudeFrames[i%int64(len(claudeFrames))])
	}
	if n > 1 {
		mark += strconv.Itoa(n)
	}
	return mark
}

// withClaude is a repo's name followed by its claudeMark, if it has one.
func (m *dashboard) withClaude(name string, r orchestrate.ServiceStatus) string {
	if mark := m.claudeMark(r); mark != "" {
		return name + " " + mark
	}
	return name
}

// colorClaude colors the claudeMark in r's padded line, so columns line up.
// It looks for any frame, since the icon may have turned since the line was
// made.
func colorClaude(line string, r orchestrate.ServiceStatus) string {
	if len(r.ClaudeSince) == 0 {
		return line
	}
	start := strings.IndexAny(line, string(claudeFrames))
	if start < 0 {
		return line
	}
	end := start + len(claudeIcon)
	for end < len(line) && line[end] >= '0' && line[end] <= '9' {
		end++
	}
	return line[:start] + claudeStyle.Render(line[start:end]) + line[end:]
}

func newDashboard(opts DashboardOptions) *dashboard {
	if opts.Refresh == 0 {
		opts.Refresh = 2 * time.Second
	}
	m := &dashboard{opts: opts, selected: map[string]bool{}, now: time.Now, lastIn: map[int]int{}, collapsed: map[string]bool{}, actions: map[string]*action{}, logsSince: map[string]time.Time{}}
	if opts.StartClaude && claudeNote() == "" {
		// Claude starts once the panel's size is known.
		m.selectProject()
		m.tab, m.claudePending = tabClaude, true
	}
	return m
}

// RunDashboard shows the interactive dashboard until the user quits.
func RunDashboard(opts DashboardOptions) error {
	_, err := tea.NewProgram(newDashboard(opts), tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

// RenderStatus is the dashboard's table as plain text, for `neptuno status`.
func RenderStatus(rows []orchestrate.ServiceStatus) string {
	d := newDashboard(DashboardOptions{})
	d.rows, d.loaded, d.cursor = append([]orchestrate.ServiceStatus(nil), rows...), true, -1
	sortRows(d.rows)
	return d.table()
}

func (m *dashboard) Init() tea.Cmd { return m.refresh() }

func (m *dashboard) refresh() tea.Cmd {
	if m.loading || m.opts.Status == nil {
		return nil
	}
	m.loading = true
	status := m.opts.Status
	cmds := []tea.Cmd{func() tea.Msg { return statusMsg(status()) }, m.loadVolumes(), m.loadTraces(), m.loadTickets()}
	if summary := m.opts.MCP; summary != nil {
		cmds = append(cmds, func() tea.Msg { return mcpMsg(summary()) })
	}
	if host := m.opts.HostWarnings; host != nil {
		cmds = append(cmds, func() tea.Msg { return hostMsg(host()) })
	}
	return tea.Batch(cmds...)
}

// spin schedules the next spinner frame while any row is busy, or Claude
// works in it.
func (m *dashboard) spin() tea.Cmd {
	if m.spinning || !m.anyBusy() {
		return nil
	}
	m.spinning = true
	return tea.Tick(spinInterval, func(time.Time) tea.Msg { return spinMsg{} })
}

func (m *dashboard) anyBusy() bool {
	for _, r := range m.rows {
		if len(r.ClaudeSince) > 0 || r.Progress != nil && r.State() == r.Progress.Phase {
			return true
		}
	}
	return false
}

// probeMCP has the next refresh probe the MCP servers again.
func (m *dashboard) probeMCP() {
	if m.opts.ProbeMCP != nil {
		m.opts.ProbeMCP()
	}
}

func (m *dashboard) tick() tea.Cmd {
	return tea.Tick(m.opts.Refresh, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *dashboard) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case statusMsg:
		first := !m.loaded
		m.rows, m.loaded, m.loading, m.updated = msg, true, false, m.now()
		sortRows(m.rows)
		m.clampCursor()
		// A new project opens on its empty Repos list, which says how to
		// add one; the list stops being a stop once it has repos.
		if m.hasRepos() {
			m.onAddRepo = false
		} else if first && !m.onProject && !m.onTicket {
			m.onAddRepo = true
		}
		if m.focus != "" {
			before := m.cursor
			m.focusRow()
			if m.cursor != before {
				m.scroll = 0
				m.lastIn[m.section(m.cursor)] = m.cursor
				return m, m.fetchPanel()
			}
		}
		if first {
			return m, tea.Batch(m.tick(), m.fetchPanel(), m.spin())
		}
		return m, m.spin()
	case spinMsg:
		m.spinning = false
		return m, m.spin()
	case hostMsg:
		m.hostWarnings = msg
		return m, nil
	case mcpMsg:
		sum := orchestrate.MCPSummary(msg)
		m.mcp = &sum
		return m, nil
	case tickMsg:
		// Looking inside a volume can take a while, so its panel loads once
		// per visit, and again after it is cleared.
		panel := m.fetchPanel()
		if _, onVolume := m.currentVolume(); onVolume && m.panel.key == m.panelKey() {
			panel = nil
		}
		return m, tea.Batch(m.refresh(), m.tick(), panel)
	case panelMsg:
		if msg.key == m.panelKey() {
			m.panel = msg
		}
		return m, nil
	case volumesMsg:
		_, wasOn := m.currentVolume()
		m.volumes, m.volumesErr = msg.list, msg.err
		sortVolumes(m.volumes)
		m.clampCursor()
		if _, on := m.currentVolume(); on && !wasOn {
			return m, m.fetchPanel()
		}
		return m, nil
	case ticketsMsg:
		before := m.place()
		m.setTickets(msg)
		return m, m.moved(before, nil)
	case ticketPlanMsg:
		if m.ask == msg.ask && m.ask != nil {
			m.ask.loading, m.ask.plan, m.ask.prs, m.ask.err = false, msg.plan, msg.prs, msg.err
		}
		return m, nil
	case tracesMsg:
		m.setTraces(msg)
		return m, nil
	case actionMsg:
		return m, m.handleAction(msg)
	case doneMsg:
		if msg.err != nil {
			m.message = warnStyle.Render(fmt.Sprintf("%s failed: %v", msg.action, msg.err))
		} else {
			m.message = msg.action + " done"
		}
		m.probeMCP()
		return m, m.refresh()
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.claudePending {
			m.claudePending = false
			return m, m.startClaude(m.claudeSize())
		}
		return m, nil
	case claudeOutputMsg, claudeExitMsg:
		return m, m.updateClaude(msg)
	case tea.MouseMsg:
		return m, m.mouse(msg)
	case tea.KeyMsg:
		if m.claudeHasKeys() {
			return m, m.claudeKeyMsg(msg)
		}
		m.claudeFocus = false
		before := m.place()
		var model tea.Model = m
		var cmd tea.Cmd
		if m.form != nil {
			m.message = ""
			cmd = m.formKey(msg)
		} else if m.ticketForm != nil {
			m.message = ""
			cmd = m.ticketFormKey(msg)
		} else {
			model, cmd = m.key(msg.String())
		}
		return model, m.moved(before, cmd)
	}
	return m, nil
}

// place is where the cursor and the right panel's tab are.
type place struct {
	cursor, tab                int
	onAdd, onProject, onTicket bool
	ticket                     string
}

func (m *dashboard) place() place {
	t, _ := m.currentTicket()
	return place{m.cursor, m.tab, m.onAddRepo, m.onProject, m.onTicket, t.Name}
}

// moved tidies up after a key or click that may have moved the cursor or
// the tab from before, and loads the new panel.
func (m *dashboard) moved(before place, cmd tea.Cmd) tea.Cmd {
	// A search belongs to its list: moving to another one drops it.
	if m.search != nil && !m.search.typing && m.search.section != m.searchSection() {
		m.search = nil
	}
	// The Claude tab belongs to the Project box.
	if m.tab == tabClaude && !m.onProject {
		m.tab = tabInfo
	}
	if m.place() != before {
		m.scroll = 0
		if m.cursor < m.total() && !m.offList() {
			m.lastIn[m.section(m.cursor)] = m.cursor
		}
		cmd = tea.Batch(cmd, m.fetchPanel())
	}
	return cmd
}

// clampCursor keeps the cursor on a row after the lists change.
func (m *dashboard) clampCursor() {
	m.cursor = max(0, min(m.cursor, m.total()-1))
}

func (m *dashboard) current() (orchestrate.ServiceStatus, bool) {
	if m.offList() || m.cursor < 0 || m.cursor >= len(m.rows) {
		return orchestrate.ServiceStatus{}, false
	}
	return m.rows[m.cursor], true
}

// targets are the selected rows, or the one under the cursor.
func (m *dashboard) targets() []string {
	var names []string
	for _, r := range m.rows {
		if m.selected[r.Name] {
			names = append(names, r.Name)
		}
	}
	if len(names) == 0 {
		if r, ok := m.current(); ok {
			names = []string{r.Name}
		}
	}
	return names
}

func (m *dashboard) key(key string) (tea.Model, tea.Cmd) {
	m.message = ""
	if m.search != nil && m.search.typing {
		m.searchKey(key)
		return m, nil
	}
	if m.envs != nil {
		return m, m.envKey(key)
	}
	if m.menu != nil {
		return m, m.menuKey(key)
	}
	if m.ask != nil {
		return m, m.askKey(key)
	}
	if m.historyOpen != nil {
		return m, m.historyKeyPress(key)
	}
	if m.actionsFocus {
		return m, m.actionsKey(key)
	}
	if m.tab == tabActions && key == "enter" && m.confirm == "" {
		m.actionsFocus, m.actionCursor = true, 0
		return m, nil
	}
	return m.dispatch(key)
}

// dispatch does what key does on the item under the cursor.
func (m *dashboard) dispatch(key string) (tea.Model, tea.Cmd) {
	switch {
	case key == "/":
		m.confirm = ""
		m.startSearch()
		return m, nil
	case m.searchActive() && (key == "n" || key == "N"):
		// While a search is on, n and N move between its matches, as in
		// vim; esc ends it, and n adds a repo again.
		m.confirm = ""
		m.nextMatch(map[string]int{"n": 1, "N": -1}[key])
		return m, nil
	case m.searchActive() && key == "esc" && m.confirm == "":
		m.search = nil
		return m, nil
	}
	if m.onProject {
		if cmd, handled := m.projectKey(key); handled {
			return m, cmd
		}
	}
	if m.onTicket {
		if cmd, handled := m.ticketKey(key); handled {
			return m, cmd
		}
	}
	if v, onVolume := m.currentVolume(); onVolume {
		if cmd, handled := m.volumeKey(v, key); handled {
			return m, cmd
		}
	}
	if t, onTrace := m.currentTrace(); onTrace {
		if cmd, handled := m.traceKey(t, key); handled {
			return m, cmd
		}
	}
	if it, onFolder := m.currentTraceFolder(); onFolder {
		if cmd, handled := m.folderKey(it, key); handled {
			return m, cmd
		}
	}
	m.confirm = ""
	row, ok := m.current()
	switch key {
	case "m":
		switch {
		case !ok:
		case len(row.MCP) == 0:
			m.message = row.Name + " declares no MCP servers; add them to neptuno.yml under repos." + row.Name + ".mcp"
		default:
			m.menu = newMCPMenu(row)
		}
	case "e":
		switch {
		case !ok:
		case !row.Repo:
			m.message = row.Name + " is a container from compose.yml; envs belong to repos"
		default:
			m.envs = &envChooser{row: row}
			for i, name := range row.Envs {
				if name == row.Env {
					m.envs.cursor = i
				}
			}
		}
	case "q", "esc", "ctrl+c":
		// An esc meant for Claude, which uses it, must not end it along
		// with the dashboard.
		if key == "esc" && m.claudeTab != nil && !m.claudeTab.exited() {
			m.message = "Claude Code is running: c goes to it, q quits both"
			return m, nil
		}
		return m, tea.Quit
	case "tab", "right", "l":
		// Jump to the next list on the left that has rows, where the
		// cursor last was in it.
		m.jumpSection(1)
	case "shift+tab", "left", "h":
		m.jumpSection(-1)
	case "]":
		m.nextTab(1)
	case "[":
		m.nextTab(-1)
	case "pgup", "ctrl+u", "pgdown", "ctrl+d":
		// Logs scroll back from the end; the other tabs scroll down.
		step := 10
		if (key == "pgup" || key == "ctrl+u") == (m.tab != tabLogs) {
			step = -10
		}
		m.scroll = max(0, m.scroll+step)
	case "up", "k":
		switch {
		case m.onProject:
		case m.onAddRepo:
			m.aboveRepos()
		case m.cursor > 0:
			m.cursor--
		case !m.hasRepos():
			// Above the first service is the empty Repos list.
			m.onAddRepo = true
		default:
			// Above the first repo are the tickets, or the Project box.
			m.aboveRepos()
		}
	case "down", "j":
		switch {
		case m.onProject:
			m.leaveProject()
		case m.onAddRepo:
			if m.total() > 0 {
				m.onAddRepo, m.cursor = false, 0
			}
		case m.cursor < m.total()-1:
			m.cursor++
		}
	case " ", "x":
		if ok {
			m.selected[row.Name] = !m.selected[row.Name]
		}
	case "a":
		all := len(m.selected) < len(m.rows)
		m.selected = map[string]bool{}
		if all {
			for _, r := range m.rows {
				m.selected[r.Name] = true
			}
		}
	case "f":
		m.probeMCP()
		return m, m.refresh()
	case "n":
		m.openAddForm()
	case "t":
		if m.opts.Tickets != nil {
			m.openTicketForm(nil)
		}
	case "u":
		if names := m.targets(); len(names) > 0 {
			m.selected = map[string]bool{}
			return m, m.run("up "+strings.Join(names, " "), names, append([]string{"up", "--detach"}, names...)...)
		}
	case "s":
		if names := m.targets(); len(names) > 0 {
			m.selected = map[string]bool{}
			return m, m.run("down "+strings.Join(names, " "), names, append([]string{"down"}, names...)...)
		}
	case "r":
		switch {
		case !ok:
		case !row.Repo:
			m.message = "restart works on repos; press s then u to restart a service"
		case !row.Supervised:
			m.message = row.Name + " is not running; press u to start it"
		default:
			return m, m.run("restart "+row.Name, []string{row.Name}, "restart", row.Name)
		}
	case "b":
		switch {
		case !ok:
		case !row.Build:
			m.message = row.Name + " has no build section in compose.yml, so there is no image to rebuild"
		default:
			return m, m.run("rebuild "+row.Name, []string{row.Name}, "rebuild", "--detach", row.Name)
		}
	case "c":
		return m, m.claude()
	case "g":
		if ok {
			return m, m.lazygit(row)
		}
	case "v":
		if ok {
			return m, m.editor(row)
		}
	case "enter":
		switch {
		case m.onAddRepo:
			m.openAddForm()
		case !ok:
		case m.tab == tabLazygit:
			return m, m.lazygit(row)
		case !row.Repo:
			m.message = row.Name + " is a container; it has no window"
		case !row.Window:
			m.message = row.Name + " has no window; press u to start it"
		default:
			return m, m.open(row.Name)
		}
	}
	return m, nil
}

// envKey handles a key while the env chooser is open.
func (m *dashboard) envKey(key string) tea.Cmd {
	c := m.envs
	switch key {
	case "ctrl+c":
		return tea.Quit
	case "esc", "q", "e":
		m.envs = nil
	case "up", "k":
		if c.cursor > 0 {
			c.cursor--
		}
	case "down", "j":
		if c.cursor < len(c.row.Envs)-1 {
			c.cursor++
		}
	case "enter":
		m.envs = nil
		if c.cursor >= len(c.row.Envs) {
			return nil
		}
		repo, config := c.row.Name, c.row.Envs[c.cursor]
		if config == c.row.Env {
			m.message = repo + " already uses " + config
			return nil
		}
		return m.runAll(fmt.Sprintf("switch %s to %s", repo, config), []string{repo}, switchEnvCommands(c.row, config)...)
	}
	return nil
}

// switchEnvCommands sets a repo's env and, when it is running, restarts it
// with the new one: up recreates the container, whose env_file changed, and
// its processes with it; a host repo's processes reread the env on restart,
// after up starts what the repo depends on in the new env.
func switchEnvCommands(r orchestrate.ServiceStatus, config string) [][]string {
	cmds := [][]string{{"env", "use", r.Name + "=" + config}}
	switch {
	case !r.Running():
	case r.RunMode == "host":
		cmds = append(cmds, []string{"up", "--detach", r.Name}, []string{"restart", r.Name})
	default:
		cmds = append(cmds, []string{"up", "--detach", r.Name})
	}
	return cmds
}

// claude moves to the project's Claude Code, in the Project box's Claude
// tab, starting it if it isn't running, and hands it the keyboard.
func (m *dashboard) claude() tea.Cmd {
	m.confirm, m.search = "", nil
	m.selectProject()
	m.tab = tabClaude
	return m.startClaude(m.claudeSize())
}

// foreground runs an interactive neptuno command with the terminal,
// keeping its output on screen when it fails.
func (m *dashboard) foreground(action string, args ...string) tea.Cmd {
	command := procfile.Quote(m.opts.Neptuno)
	for _, a := range args {
		command += " " + procfile.Quote(a)
	}
	script := command + ` || { status=$?; echo; echo "Press enter to return to the dashboard."; read _; exit $status; }`
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = m.opts.Root
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return doneMsg{action, err} })
}

// open shows a repo's window: it switches to it inside the multiplexer, or
// attaches to the session outside it, coming back here on detach.
func (m *dashboard) open(window string) tea.Cmd {
	if m.opts.Mux == nil {
		return func() tea.Msg { return doneMsg{"open " + window, errors.New("no multiplexer")} }
	}
	attach, err := m.opts.Mux.Focus(window)
	if err != nil || attach == nil {
		return func() tea.Msg {
			if err != nil {
				return doneMsg{"open " + window, err}
			}
			return nil
		}
	}
	return tea.ExecProcess(attach, func(err error) tea.Msg {
		if err != nil {
			return doneMsg{"open " + window, err}
		}
		return nil
	})
}

func (m *dashboard) View() string {
	if m.loaded && m.width >= 70 && m.height >= 14 {
		return m.layoutView()
	}
	return m.compactView()
}

// compactView is the dashboard as a plain list, for small terminals.
func (m *dashboard) compactView() string {
	var b strings.Builder
	title := nameStyle.Render("Neptuno") + " · " + m.opts.Project
	if !m.updated.IsZero() {
		title += labelStyle.Render("  updated " + m.updated.Format("15:04:05"))
	}
	b.WriteString(title + "\n\n")
	if !m.loaded {
		b.WriteString("Loading…\n")
		return b.String()
	}
	b.WriteString(m.table())
	for _, w := range m.hostWarnings {
		b.WriteString(warningLine(w) + "\n")
	}
	if m.form != nil {
		b.WriteString("\n" + m.formView() + "\n")
	} else if m.ticketForm != nil {
		b.WriteString("\n" + m.ticketFormView(0) + "\n")
	} else if m.ask != nil {
		b.WriteString("\n" + m.askView(max(40, m.width)) + "\n")
	} else if m.envs != nil {
		b.WriteString("\n" + m.envView())
	} else if t, ok := m.currentTicket(); ok {
		b.WriteString("\n" + m.ticketPanel(t, max(40, m.width)) + "\n")
	} else if m.onTicket {
		b.WriteString("\n" + newTicketHelp + "\n")
	} else if v, ok := m.currentVolume(); ok {
		b.WriteString("\n" + m.volumePanel(v, max(40, m.width)) + "\n")
	} else if m.historyOpen != nil {
		b.WriteString("\n" + m.historyPanel(max(40, m.width)) + "\n")
	} else if t, ok := m.currentTrace(); ok {
		b.WriteString("\n" + m.tracePanel(t, max(40, m.width)) + "\n")
	} else if it, ok := m.currentTraceFolder(); ok {
		b.WriteString("\n" + m.folderPanel(it, max(40, m.width)) + "\n")
	} else if m.onProject {
		b.WriteString("\n" + m.projectPanel(m.width))
	} else if m.onAddRepo {
		b.WriteString("\n" + addRepoHelp + "\n")
	} else if r, ok := m.current(); ok {
		b.WriteString("\n" + m.details(r, m.width))
	}
	if m.message != "" {
		b.WriteString("\n" + m.message + "\n")
	}
	if p := m.searchPrompt(); p != "" {
		b.WriteString("\n" + p + "\n")
	}
	help := "↑↓ move · ←→ list · / search · space select · enter open window · u up · s stop · r restart · b rebuild · e env · c claude · n add repo · f refresh · q quit"
	if m.envs != nil {
		help = "↑↓ move · enter switch · esc cancel"
	}
	if m.form != nil {
		help = "↑↓ field · ←→ stack · space toggle · enter add · esc cancel"
	}
	if _, ok := m.currentVolume(); ok {
		help = "↑↓ move · ←→ list · enter clear · q quit"
		if m.confirm != "" {
			help = "y delete · any other key cancels"
		}
	}
	if _, ok := m.currentTrace(); ok {
		help = "↑↓ move · ←→ list · enter open in Trace Viewer · r run again · d delete · y copy link · q quit"
	}
	if _, ok := m.currentTraceFolder(); ok {
		help = "↑↓ move · ←→ list · enter open/close folder · r run again · d delete · q quit"
	}
	if _, ok := m.currentTraceItem(); ok && strings.HasPrefix(m.confirm, "delete:") {
		help = "y delete · any other key cancels"
	}
	if m.onTicket {
		help = "↑↓ move · ←→ list · enter switch · u up · s stop · e edit · p pull requests · d close · t new ticket · q quit"
	}
	if m.ticketForm != nil {
		help = "↑↓ field · space change · enter next / save · esc cancel"
	}
	if m.searchActive() {
		help = "n next match · N previous match · esc end search · " + help
	}
	if m.search != nil && m.search.typing {
		help = "type to search · enter confirm · esc cancel"
	}
	b.WriteString("\n" + helpStyle.Render(help) + "\n")
	if m.width > 0 {
		lines := strings.Split(b.String(), "\n")
		for i, l := range lines {
			lines[i] = lipgloss.NewStyle().MaxWidth(m.width).Render(l)
		}
		return strings.Join(lines, "\n")
	}
	return b.String()
}

// table lists the repos, then the other services, one row each.
func (m *dashboard) table() string {
	if len(m.rows) == 0 && !m.onAddRepo {
		return "compose.yml has no services yet; press n to add a repo.\n"
	}
	repoHead := []string{"REPO", "STATE", "PROCESSES", "BRANCH", "COMMIT", "DATE", "ENV"}
	svcHead := []string{"SERVICE", "STATE", "PORTS"}
	var repos, svcs [][]string
	var repoIdx, svcIdx []int
	for i, r := range m.rows {
		if r.Repo {
			repos, repoIdx = append(repos, m.repoCells(r)), append(repoIdx, i)
		} else {
			svcs, svcIdx = append(svcs, m.serviceCells(r)), append(svcIdx, i)
		}
	}
	// Both tables share the name and state columns, so they line up.
	widths := columnWidths(append([][]string{repoHead, svcHead}, append(repos, svcs...)...))
	var b strings.Builder
	write := func(head []string, rows [][]string, idx []int) {
		if len(rows) == 0 {
			return
		}
		b.WriteString("    " + headerStyle.Render(formatRow(head, widths)) + "\n")
		for j, cells := range rows {
			r := m.rows[idx[j]]
			mark := "  "
			if m.selected[r.Name] {
				mark = "✓ "
			}
			cells = append([]string(nil), cells...)
			line := formatRow(cells, widths)
			// Color the state after padding, so escapes don't skew columns.
			state := cells[1]
			line = strings.Replace(line, state, stateStyle(r).Render(state), 1)
			line = colorClaude(line, r)
			if r.Repo {
				// ENV is the last column, so it can be colored in place.
				envs := cells[len(cells)-1]
				line = strings.TrimSuffix(line, envs) + envList(r, " ")
			}
			if m.cursorAt(idx[j]) {
				b.WriteString(cursorStyle.Render("> ") + mark + line + "\n")
			} else {
				b.WriteString("  " + mark + line + "\n")
			}
		}
	}
	if m.onAddRepo {
		b.WriteString(cursorStyle.Render("> ") + "  " + addRepoLine + "\n\n")
	}
	write(repoHead, repos, repoIdx)
	if len(repos) > 0 && len(svcs) > 0 {
		b.WriteString("\n")
	}
	write(svcHead, svcs, svcIdx)
	if len(m.volumes) > 0 {
		head := []string{"VOLUME", "STATE", "USED BY"}
		cells := [][]string{head}
		for _, v := range m.volumes {
			cells = append(cells, m.volumeCells(v))
		}
		vw := columnWidths(cells)
		b.WriteString("\n    " + headerStyle.Render(formatRow(head, vw)) + "\n")
		for j, c := range cells[1:] {
			line := formatRow(c, vw)
			line = strings.Replace(line, c[1], volumeStyleFor(c[1])(c[1]), 1)
			if m.cursorAt(len(m.rows) + j) {
				b.WriteString(cursorStyle.Render("> ") + "  " + line + "\n")
			} else {
				b.WriteString("    " + line + "\n")
			}
		}
	}
	if m.showTraces() {
		items := m.traceItems()
		b.WriteString("\n    " + headerStyle.Render("PROJECT INTEGRATION TESTS") + "\n")
		if len(items) == 0 {
			b.WriteString("    " + labelStyle.Render(noTraces) + "\n")
		}
		for j, line := range m.traceRows(items) {
			if m.cursorAt(len(m.rows) + len(m.volumes) + j) {
				b.WriteString(cursorStyle.Render("> ") + "  " + line + "\n")
			} else {
				b.WriteString("    " + line + "\n")
			}
		}
	}
	return b.String()
}

// jumpSection moves the cursor to the next list in direction dir (1 down,
// -1 up, wrapping around) that has rows, where the cursor last was in it.
func (m *dashboard) jumpSection(dir int) {
	// The Project box comes before the lists.
	order := []int{sectionProject}
	if m.showTickets() {
		order = append(order, sectionTickets)
	}
	for s := range m.sections() {
		order = append(order, s)
	}
	at := slices.Index(order, m.focusSection())
	for range order {
		at = (at + dir + len(order)) % len(order)
		s := order[at]
		if s == sectionProject {
			m.selectProject()
			return
		}
		if s == sectionTickets {
			m.selectTickets()
			return
		}
		m.onProject, m.onTicket = false, false
		if s == sectionRepos && !m.hasRepos() {
			// The empty Repos list is a stop, to add a repo from.
			m.onAddRepo = true
			return
		}
		m.onAddRepo = false
		if i, seen := m.lastIn[s]; seen && i < m.total() && m.section(i) == s {
			m.cursor = i
			return
		}
		for i := 0; i < m.total(); i++ {
			if m.section(i) == s {
				m.cursor = i
				return
			}
		}
	}
}

func (m *dashboard) repoCells(r orchestrate.ServiceStatus) []string {
	procs := "-"
	if r.Supervised {
		up := 0
		for _, p := range r.Processes {
			if p.Status == "running" {
				up++
			}
		}
		procs = fmt.Sprintf("%d/%d running", up, len(r.Processes))
	}
	branch, commit, date := "-", "-", "-"
	if g := r.Git; g != nil {
		branch, commit = g.Branch, g.Commit
		if g.Dirty {
			commit += "*"
		}
		if !g.Date.IsZero() {
			date = m.formatDate(g.Date)
		}
	}
	name := r.Name
	if len(r.MCP) > 0 {
		name += " (mcp)"
	}
	name = m.withClaude(name, r)
	return []string{name, m.stateLabel(r), procs, branch, commit, date, plainEnvList(r)}
}

// plainEnvList lists a repo's envs with the active one in brackets, such as
// "[local] staging production".
func plainEnvList(r orchestrate.ServiceStatus) string {
	var out []string
	for _, name := range envNames(r) {
		if name == r.Env {
			name = "[" + name + "]"
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

// envList is plainEnvList with the active env highlighted and the others
// faint.
func envList(r orchestrate.ServiceStatus, sep string) string {
	var out []string
	for _, name := range envNames(r) {
		if name == r.Env {
			out = append(out, okStyle.Render("["+name+"]"))
		} else {
			out = append(out, labelStyle.Render(name))
		}
	}
	return strings.Join(out, sep)
}

func envNames(r orchestrate.ServiceStatus) []string {
	if len(r.Envs) == 0 && r.Env != "" {
		return []string{r.Env}
	}
	return r.Envs
}

// envView is the env chooser, in place of the details.
func (m *dashboard) envView() string {
	c := m.envs
	var b strings.Builder
	b.WriteString(nameStyle.Render("Switch "+c.row.Name+"'s env") + labelStyle.Render(" (now "+c.row.Env+")") + "\n")
	for i, name := range c.row.Envs {
		line := name
		if name == c.row.Env {
			line += labelStyle.Render("  current")
		}
		if i == c.cursor {
			b.WriteString(cursorStyle.Render("> "+name) + strings.TrimPrefix(line, name) + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	switch {
	case !c.row.Running():
		b.WriteString(labelStyle.Render(c.row.Name+" is stopped; the env applies the next time it starts.") + "\n")
	case c.row.RunMode == "host":
		b.WriteString(labelStyle.Render("Switching restarts "+c.row.Name+"'s processes.") + "\n")
	default:
		b.WriteString(labelStyle.Render("Switching recreates "+c.row.Name+"'s container and restarts its processes.") + "\n")
	}
	return b.String()
}

func (m *dashboard) serviceCells(r orchestrate.ServiceStatus) []string {
	ports := strings.Join(r.Ports, ", ")
	if ports == "" {
		ports = "-"
	}
	return []string{r.Name, m.stateLabel(r), ports}
}

func (m *dashboard) stateLabel(r orchestrate.ServiceStatus) string {
	if p := r.Progress; p != nil && r.State() == p.Phase {
		return m.spinner() + " " + progressLabel(p)
	}
	dot := "○"
	if r.Running() {
		dot = "●"
	}
	return dot + " " + r.State()
}

// spinner is the spinner's frame now; `neptuno status`, printed once, gets
// a still one.
func (m *dashboard) spinner() string {
	if m.opts.Status == nil {
		return "◌"
	}
	n := m.now().UnixMilli() / spinInterval.Milliseconds()
	return string(spinnerFrames[n%int64(len(spinnerFrames))])
}

// progressLabel is a phase with how far along it is, such as building 3/7.
func progressLabel(p *orchestrate.Progress) string {
	if p.Steps > 0 && (p.Phase == orchestrate.PhaseBuilding || p.Phase == orchestrate.PhasePulling) {
		return fmt.Sprintf("%s %d/%d", p.Phase, p.Step, p.Steps)
	}
	return p.Phase
}

// progressLines describe what up is doing to a service, for its details.
func (m *dashboard) progressLines(r orchestrate.ServiceStatus, add func(label, value string)) {
	p := r.Progress
	if p == nil || (r.State() != p.Phase) {
		return
	}
	now := m.now()
	what := map[string]string{
		orchestrate.PhaseWaiting:  "its image is ready; waiting for the others to pull or build",
		orchestrate.PhasePulling:  "pulling its image",
		orchestrate.PhaseBuilding: "building its image",
		orchestrate.PhaseCreating: "creating its container",
		orchestrate.PhaseStarting: "starting its container",
	}[p.Phase]
	if what == "" {
		what = p.Phase
	}
	what += labelStyle.Render(" for " + elapsed(now.Sub(p.Since)))
	add("Up", busyStyle.Render(m.spinner())+" "+what)
	switch {
	case p.Phase == orchestrate.PhaseBuilding && p.Steps > 0:
		add("Step", fmt.Sprintf("%d of %d · %s", p.Step, p.Steps, p.Detail))
	case p.Phase == orchestrate.PhaseBuilding && p.Detail != "":
		add("Step", p.Detail)
	case p.Phase == orchestrate.PhasePulling && p.Steps > 0:
		add("Layers", fmt.Sprintf("%d of %d done", p.Step, p.Steps))
	}
	if p.Output != "" {
		add("Output", p.Output)
	}
	if p.Phase != orchestrate.PhaseWaiting {
		quiet := now.Sub(p.Updated)
		if quiet >= 10*time.Second {
			add("", labelStyle.Render("no output for "+elapsed(quiet)+"; long steps, such as compiling, print nothing until they finish"))
		}
	}
}

// elapsed is a duration in whole seconds, such as 1m12s.
func elapsed(d time.Duration) string {
	return max(0, d).Truncate(time.Second).String()
}

func stateStyle(r orchestrate.ServiceStatus) lipgloss.Style {
	switch r.State() {
	case "running":
		return okStyle
	case "stopped":
		return headerStyle
	case orchestrate.PhaseWaiting, orchestrate.PhasePulling, orchestrate.PhaseBuilding, orchestrate.PhaseCreating:
		return busyStyle
	case "starting":
		if r.Progress != nil {
			return busyStyle
		}
		return warnStyle
	case "partial", "created", "restarting", "paused":
		return warnStyle
	}
	return errStyle
}

func columnWidths(rows [][]string) []int {
	var w []int
	for _, row := range rows {
		for i, c := range row {
			if i >= len(w) {
				w = append(w, 0)
			}
			if n := lipgloss.Width(c); n > w[i] {
				w[i] = n
			}
		}
	}
	return w
}

func formatRow(cells []string, widths []int) string {
	var b strings.Builder
	for i, c := range cells {
		if i == len(cells)-1 {
			b.WriteString(c)
			break
		}
		b.WriteString(c + strings.Repeat(" ", widths[i]-lipgloss.Width(c)+2))
	}
	return b.String()
}

// warningMark starts a warning line, which the panel wraps rather than
// truncates.
const warningMark = "⚠ "

func warningLine(w string) string {
	return warnStyle.Render(warningMark + w)
}

// wrapWarnings wraps the warning lines in lines to width.
func wrapWarnings(lines []string, width int) []string {
	var out []string
	for _, l := range lines {
		if width > 10 && strings.Contains(l, warningMark) {
			out = append(out, strings.Split(ansi.Wrap(l, width, ""), "\n")...)
			continue
		}
		out = append(out, l)
	}
	return out
}

// StatusWarnings lists what `neptuno status` warns about below the
// tables: each repo's stopped processes that could not start, and the
// overmind daemons an older neptuno left running.
func StatusWarnings(rows []orchestrate.ServiceStatus, host []string) string {
	var b strings.Builder
	for _, r := range rows {
		for _, w := range r.Warnings {
			b.WriteString(warningLine(r.Name+": "+w) + "\n")
		}
	}
	for _, w := range host {
		b.WriteString(warningLine(w) + "\n")
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n" + b.String()
}

// healthLabel says whether an MCP server answered the last check.
func healthLabel(r orchestrate.ServiceStatus, id string) string {
	h, ok := r.MCPHealth[id]
	switch {
	case !r.Running():
		return labelStyle.Render("stopped")
	case !ok:
		return labelStyle.Render("checking")
	case h == mcp.Up:
		return okStyle.Render("● answering")
	case h == mcp.NotFound:
		return warnStyle.Render("● nothing at this path")
	}
	return errStyle.Render("● not answering")
}

// hyperlink shows a URL as an OSC 8 link, which terminals that support it
// make clickable and others print as plain text. A wildcard is shown as is,
// since it names many hosts.
func hyperlink(l proxy.Link) string {
	if l.Pattern {
		return l.URL
	}
	return ansi.SetHyperlink(l.URL) + linkStyle.Render(l.URL) + ansi.ResetHyperlink()
}

func (m *dashboard) formatDate(t time.Time) string {
	t = t.Local()
	layout := "Jan 2 15:04"
	if t.Year() != m.now().Year() {
		layout = "Jan 2 2006"
	}
	return t.Format(layout) + " (" + relative(m.now().Sub(t)) + ")"
}

// relative is a short age, such as 5m ago or 3d ago.
func relative(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo ago", int(d.Hours()/24/30))
	}
	return fmt.Sprintf("%dy ago", int(d.Hours()/24/365))
}
