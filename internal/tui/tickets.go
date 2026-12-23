package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/robertoplancarte/neptuno/internal/ticket"
)

// sectionTickets is the Tickets box, between the Project box and the Repos
// list. Its rows are apart from the lists' rows: ticketCursor is on them
// while onTicket is set, and m.cursor stays where it was.
const sectionTickets = -3

// newTicketLine is the empty Tickets list's one line.
const newTicketLine = "+ New ticket (enter or t)"

type (
	// ticketsMsg carries the project's tickets, once loaded.
	ticketsMsg struct {
		list []orchestrate.TicketInfo
		err  error
	}
	// ticketPlanMsg carries what a switch would do, once checked.
	ticketPlanMsg struct {
		ask  *ticketAsk
		plan orchestrate.TicketPlan
		prs  orchestrate.TicketPRPlan
		err  error
	}
)

// ticketAsk is the question before switching to a ticket, closing one or
// opening its pull requests.
type ticketAsk struct {
	info  orchestrate.TicketInfo
	close bool
	pr    bool
	// loading is true while the plan is being made.
	loading bool
	plan    orchestrate.TicketPlan
	prs     orchestrate.TicketPRPlan
	err     error
}

// ticketAction is the key of a ticket's last action in m.actions.
func ticketAction(name string) string { return "ticket:" + name }

// loadTickets lists the tickets off the UI goroutine.
func (m *dashboard) loadTickets() tea.Cmd {
	list := m.opts.Tickets
	if list == nil {
		return nil
	}
	return func() tea.Msg {
		tickets, err := list()
		return ticketsMsg{tickets, err}
	}
}

// setTickets takes a new list, keeping the cursor on its ticket.
func (m *dashboard) setTickets(msg ticketsMsg) {
	name := m.focusTicket
	if t, ok := m.currentTicket(); ok && name == "" {
		name = t.Name
	}
	m.tickets, m.ticketsErr = msg.list, msg.err
	for i, t := range m.tickets {
		if t.Name == name {
			m.ticketCursor = i
			if m.focusTicket != "" {
				m.selectTickets()
			}
			m.focusTicket = ""
		}
	}
	m.ticketCursor = max(0, min(m.ticketCursor, len(m.tickets)-1))
	if m.onTicket && !m.showTickets() {
		m.selectProject()
	}
}

// showTickets says whether the Tickets box is there. An empty one gives way
// in a short window.
func (m *dashboard) showTickets() bool {
	return m.opts.Tickets != nil && (len(m.tickets) > 0 || m.height >= 24)
}

// selectTickets moves the cursor to the Tickets box.
func (m *dashboard) selectTickets() {
	m.onTicket, m.onProject, m.onAddRepo = true, false, false
}

// aboveRepos moves the cursor up from the Repos list: to the last ticket, or
// the Project box.
func (m *dashboard) aboveRepos() {
	if !m.showTickets() {
		m.selectProject()
		return
	}
	m.selectTickets()
	m.ticketCursor = max(0, len(m.tickets)-1)
}

// currentTicket is the ticket under the cursor, if it is on one.
func (m *dashboard) currentTicket() (orchestrate.TicketInfo, bool) {
	if !m.onTicket || m.ticketCursor >= len(m.tickets) {
		return orchestrate.TicketInfo{}, false
	}
	return m.tickets[m.ticketCursor], true
}

// ticketTargets are what an action on the ticket reports to: its panel, and
// the Logs tab of each repo and service it runs or changes.
func (m *dashboard) ticketTargets(t orchestrate.TicketInfo) []string {
	out := []string{ticketAction(t.Name)}
	for _, r := range m.rows {
		if slices.Contains(t.Change, r.Name) || slices.Contains(t.Runs(), r.Name) {
			out = append(out, r.Name)
		}
	}
	return out
}

// ticketKey handles the keys that act on the Tickets box. It reports whether
// it handled key.
func (m *dashboard) ticketKey(key string) (tea.Cmd, bool) {
	t, ok := m.currentTicket()
	switch key {
	case "up", "k":
		if m.ticketCursor > 0 {
			m.ticketCursor--
		} else {
			m.selectProject()
		}
		return nil, true
	case "down", "j":
		if m.ticketCursor < len(m.tickets)-1 {
			m.ticketCursor++
		} else {
			m.toRepos()
		}
		return nil, true
	}
	if !ok {
		if key == "enter" {
			m.openTicketForm(nil)
			return nil, true
		}
		return nil, slices.Contains([]string{"u", "s", "r", "e", "d", "b", "m", "g", "v", " ", "x", "a"}, key)
	}
	switch key {
	case "enter":
		if t.Err != nil {
			m.message = warnStyle.Render(t.Err.Error())
			return nil, true
		}
		return m.askTicket(t, false), true
	case "d":
		return m.askTicket(t, true), true
	case "e":
		if t.Err != nil {
			m.message = warnStyle.Render(t.Err.Error())
			return nil, true
		}
		m.openTicketForm(&t)
		return nil, true
	case "p":
		if t.Err != nil {
			m.message = warnStyle.Render(t.Err.Error())
			return nil, true
		}
		return m.askPRs(t), true
	case "u":
		if !t.Active {
			m.message = "switch to " + t.Name + " first, with enter; that starts it too"
			return nil, true
		}
		if len(t.Runs()) == 0 {
			m.message = t.Name + " runs nothing; press e to choose"
			return nil, true
		}
		return m.run("up "+t.Name, m.ticketTargets(t), append([]string{"up", "--detach"}, t.Runs()...)...), true
	case "s":
		if !t.Active {
			m.message = t.Name + " is not the active ticket"
			return nil, true
		}
		if len(t.Runs()) == 0 {
			m.message = t.Name + " runs nothing"
			return nil, true
		}
		return m.run("down "+t.Name, m.ticketTargets(t), append([]string{"down"}, t.Runs()...)...), true
	case "r", "b", "m", "g", "v", " ", "x", "a":
		m.message = "that key works on repos; enter switches to a ticket"
		return nil, true
	}
	return nil, false
}

// askTicket checks what switching to t, or closing it, would do, and then
// asks before doing it.
func (m *dashboard) askTicket(t orchestrate.TicketInfo, closing bool) tea.Cmd {
	if a := m.actions[ticketAction(t.Name)]; a != nil && a.running {
		m.message = warnStyle.Render(t.Name + " is busy with " + a.name + "; wait for it to finish")
		return nil
	}
	ask := &ticketAsk{info: t, close: closing}
	m.ask, m.scroll, m.tab = ask, 0, tabInfo
	if closing && !t.Active || m.opts.PlanTicket == nil {
		return nil // only its folder goes
	}
	ask.loading = true
	name, plan := t.Name, m.opts.PlanTicket
	if closing {
		name = ""
	}
	return func() tea.Msg {
		p, err := plan(name)
		return ticketPlanMsg{ask: ask, plan: p, err: err}
	}
}

// askPRs checks which pull requests t would open, and then asks.
func (m *dashboard) askPRs(t orchestrate.TicketInfo) tea.Cmd {
	if a := m.actions[ticketAction(t.Name)]; a != nil && a.running {
		m.message = warnStyle.Render(t.Name + " is busy with " + a.name + "; wait for it to finish")
		return nil
	}
	plan := m.opts.PlanTicketPRs
	if plan == nil {
		return nil
	}
	ask := &ticketAsk{info: t, pr: true, loading: true}
	m.ask, m.scroll, m.tab = ask, 0, tabInfo
	return func() tea.Msg {
		p, err := plan(t.Name)
		return ticketPlanMsg{ask: ask, prs: p, err: err}
	}
}

// askKey handles a key while the question is open.
func (m *dashboard) askKey(key string) tea.Cmd {
	a := m.ask
	if key == "ctrl+c" {
		return tea.Quit
	}
	if a.loading {
		if key == "esc" || key == "q" {
			m.ask = nil
		}
		return nil
	}
	m.ask = nil
	name := a.info.Name
	targets := m.ticketTargets(a.info)
	for _, mv := range a.plan.Moves {
		if !slices.Contains(targets, mv.Repo) {
			targets = append(targets, mv.Repo)
		}
	}
	switch {
	case a.err != nil:
	case a.pr && len(a.prs.Active()) == 0:
	case a.pr && key == "y":
		return m.run("ticket pr "+name, []string{ticketAction(name)}, "ticket", "pr", "--yes", name)
	case a.pr && key == "d":
		return m.run("ticket pr "+name, []string{ticketAction(name)}, "ticket", "pr", "--yes", "--draft", name)
	case a.pr:
		m.message = "nothing opened"
	case !a.close && key == "y":
		return m.run("ticket use "+name, targets, "ticket", "use", "--yes", name)
	case !a.close && key == "o" && len(a.plan.Others) > 0:
		return m.run("ticket use "+name, targets, "ticket", "use", "--yes", "--stop-others", name)
	case a.close && key == "y":
		return m.run("ticket close "+name, targets, "ticket", "close", "--yes", name)
	case a.close && key == "b":
		return m.run("ticket close "+name, targets, "ticket", "close", "--yes", "--delete-branches", name)
	default:
		m.message = "nothing changed"
	}
	return nil
}

// askView is the question, in place of the ticket's panel.
func (m *dashboard) askView(width int) string {
	a := m.ask
	verb := "Switch to "
	if a.close {
		verb = "Close "
	}
	if a.pr {
		verb = "Open pull requests for "
	}
	lines := []string{nameStyle.Render(verb + a.info.Name + "?"), ""}
	switch {
	case a.loading:
		return strings.Join(append(lines, labelStyle.Render("Checking the repos…")), "\n")
	case a.err != nil:
		lines = append(lines, strings.Split(errStyle.Render(ansi.Wrap(a.err.Error(), max(20, width), "")), "\n")...)
		return strings.Join(append(lines, "", labelStyle.Render("Press any key to go back.")), "\n")
	}
	if a.pr {
		for _, l := range a.prs.Lines() {
			lines = append(lines, strings.Split(ansi.Wrap(l, max(20, width), ""), "\n")...)
		}
		if len(a.prs.Active()) == 0 {
			return strings.Join(append(lines, "", labelStyle.Render("Nothing to open. Press any key to go back.")), "\n")
		}
		lines = append(lines, "", nameStyle.Render("Press y to push and open them on GitHub")+labelStyle.Render(", or"),
			nameStyle.Render("d to open the new ones as drafts")+labelStyle.Render("; any other key cancels."))
		return strings.Join(lines, "\n")
	}
	lines = append(lines, planLines(a.plan, width)...)
	if a.close {
		lines = append(lines, "This deletes "+ticket.Dir+"/"+a.info.Name+" with its env files.", "",
			nameStyle.Render("Press y to close it")+labelStyle.Render(" and keep its branches, or"),
			nameStyle.Render("b to close it and delete its merged branches")+labelStyle.Render("; any other key cancels."))
		return strings.Join(lines, "\n")
	}
	lines = append(lines, nameStyle.Render("Press y to switch")+labelStyle.Render("; any other key cancels."))
	if others := strings.Join(a.plan.Others, ", "); others != "" {
		lines = append(lines, nameStyle.Render("Press o to switch and stop "+others)+labelStyle.Render(", which it doesn't need."))
	}
	return strings.Join(lines, "\n")
}

// planLines say what a switch does to each repo.
func planLines(plan orchestrate.TicketPlan, width int) []string {
	var cells [][]string
	var notes, also []string
	moved := map[string]bool{}
	for _, mv := range plan.Moves {
		moved[mv.Repo] = true
		where := "stays on " + mv.From
		if mv.From != mv.To {
			where = mv.From + " → " + mv.To
		}
		does := ""
		if mv.Start {
			does = "restarts"
		}
		if mv.ResetDB {
			does += ", database reset"
		}
		cells = append(cells, []string{mv.Repo, where, does})
		if mv.Note != "" {
			notes = append(notes, mv.Repo+": "+mv.Note)
		}
	}
	for _, name := range plan.Run {
		if !moved[name] {
			also = append(also, name)
		}
	}
	var lines []string
	widths := columnWidths(cells)
	for _, c := range cells {
		lines = append(lines, "  "+formatRow(c, widths))
	}
	if len(also) > 0 {
		lines = append(lines, "  also starts "+strings.Join(also, ", "))
	}
	for _, n := range notes {
		lines = append(lines, strings.Split(labelStyle.Render(ansi.Wrap("  "+n, max(20, width), "")), "\n")...)
	}
	if resets := plan.Resets(); len(resets) > 0 {
		warning := "All data in the databases of " + strings.Join(resets, ", ") + " will be lost."
		lines = append(lines, "")
		for _, l := range strings.Split(ansi.Wrap(warning, max(20, width), ""), "\n") {
			lines = append(lines, warnStyle.Render(l))
		}
	}
	if len(lines) > 0 {
		lines = append(lines, "")
	}
	return lines
}

// ticketTitle is the right panel's title while the Tickets box has the
// cursor.
func (m *dashboard) ticketTitle() string {
	name := ""
	if t, ok := m.currentTicket(); ok {
		name = " " + t.Name
	}
	if m.tab == tabActions && m.ask == nil {
		return labelStyle.Render("Ticket"+name+" │ ") + tabActive.Render("Actions")
	}
	return tabActive.Render("Ticket") + labelStyle.Render(name+" │ Actions")
}

var newTicketHelp = strings.Join([]string{
	nameStyle.Render("No tickets yet"),
	"",
	"A ticket is a change that spans repos: a branch of the same",
	"name in each, and env values they get while you work on it.",
	"",
	"Press enter or t to start one.",
}, "\n")

// ticketPanel describes the ticket under the cursor.
func (m *dashboard) ticketPanel(t orchestrate.TicketInfo, width int) string {
	var lines []string
	add := func(label, value string) {
		lines = append(lines, labelStyle.Render(fmt.Sprintf("%-11s", label))+value)
	}
	list := func(names []string) string {
		if len(names) == 0 {
			return labelStyle.Render("none")
		}
		return strings.Join(names, ", ")
	}
	state := labelStyle.Render("not active")
	if t.Active {
		state = okStyle.Render("● active")
	}
	lines = append(lines, nameStyle.Render(t.Name)+"  "+state)
	if t.Err != nil {
		lines = append(lines, strings.Split(errStyle.Render(ansi.Wrap(t.Err.Error(), max(20, width), "")), "\n")...)
	}
	lines = append(lines, "")
	add("Branch", t.Branch)
	add("Runs", list(t.Runs()))
	if len(t.Without) > 0 {
		add("Leaves out", list(t.Without))
	}
	add("Env files", ticket.Dir+"/"+t.Name+"/<repo>.env")
	lines = append(lines, "", labelStyle.Render("Changes"))
	if m.panel.key == m.panelKey() && m.panel.text != "" {
		lines = append(lines, m.panel.text)
	} else {
		lines = append(lines, labelStyle.Render("  looking at the repos…"))
	}
	lines = append(lines, "")
	if a := m.actions[ticketAction(t.Name)]; a != nil {
		text := strings.Split(m.actionText(ticketAction(t.Name)), "\n")
		head, tail := text[0], text[1:]
		if len(tail) > volumeTail {
			tail = tail[len(tail)-volumeTail:]
		}
		lines = append(append(lines, head), append(tail, "")...)
	}
	if t.Active {
		lines = append(lines, keyStyle.Render("enter")+" applies it again, resetting its databases; "+keyStyle.Render("u")+" only starts it")
	} else {
		lines = append(lines, keyStyle.Render("enter")+" switches to it, after showing what that does")
	}
	return strings.Join(lines, "\n")
}

// ticketReposText is the part of the panel that has to ask git, which runs
// off the UI goroutine.
func ticketReposText(t orchestrate.TicketInfo, look func(ticket.Ticket) []orchestrate.TicketRepo) string {
	if look == nil {
		return "  " + strings.Join(t.Change, ", ")
	}
	var cells [][]string
	for _, r := range look(t.Ticket) {
		if r.Err != nil {
			cells = append(cells, []string{r.Repo, r.Err.Error(), ""})
			continue
		}
		on := "on " + r.On
		if len(r.On) == 40 {
			on = "at " + r.On[:7]
		}
		var notes []string
		if !r.HasBranch {
			notes = append(notes, "no "+t.Branch+" branch yet")
		}
		if r.Dirty {
			notes = append(notes, "± uncommitted changes")
		}
		switch {
		case !r.HasBranch:
		case r.Unpushed < 0:
			notes = append(notes, "no remote")
		case r.Unpushed == 1:
			notes = append(notes, "1 commit to push")
		case r.Unpushed > 1:
			notes = append(notes, fmt.Sprintf("%d commits to push", r.Unpushed))
		}
		cells = append(cells, []string{r.Repo, on, strings.Join(notes, " · ")})
	}
	widths := columnWidths(cells)
	var lines []string
	for _, c := range cells {
		lines = append(lines, "  "+formatRow(c, widths))
	}
	return strings.Join(lines, "\n")
}

// ticketLines renders the Tickets list, scrolled so the cursor shows.
func (m *dashboard) ticketLines(height, width int) []string {
	highlight := func(plain string) string {
		plain = ansi.Truncate(plain, width, "…")
		return selectedRow.Render(plain + strings.Repeat(" ", max(0, width-lipgloss.Width(plain))))
	}
	switch {
	case m.ticketsErr != nil:
		return []string{errStyle.Render(m.ticketsErr.Error())}
	case len(m.tickets) == 0 && m.onTicket:
		return []string{highlight("  " + newTicketLine)}
	case len(m.tickets) == 0:
		return []string{labelStyle.Render("none yet; press t to start one")}
	}
	var cells [][]string
	for _, t := range m.tickets {
		state := "○"
		if a := m.actions[ticketAction(t.Name)]; a != nil && a.running {
			state = "◌"
		} else if t.Active {
			state = "●"
		}
		cells = append(cells, []string{t.Name, state, strings.Join(t.Change, ", ")})
	}
	widths := columnWidths(cells)
	start := 0
	if m.onTicket && m.ticketCursor >= height {
		start = m.ticketCursor - height + 1
	}
	var lines []string
	shown := m.shownRows(sectionTickets)
	for j := start; j < len(cells) && len(lines) < height; j++ {
		*shown = append(*shown, j)
		plain := "  " + formatRow(cells[j], widths)
		switch {
		case m.onTicket && j == m.ticketCursor:
			lines = append(lines, highlight(plain))
		case m.tickets[j].Active:
			lines = append(lines, strings.Replace(plain, "●", okStyle.Render("●"), 1))
		default:
			lines = append(lines, plain)
		}
	}
	return lines
}

// ticketActions are the Actions tab's entries for the Tickets box.
func (m *dashboard) ticketActions() []menuAction {
	t, ok := m.currentTicket()
	if !ok {
		return []menuAction{{"t", "Start a new ticket", ""}, {"n", "Add a repo", ""}, {"f", "Refresh", ""}}
	}
	broken, inactive := "", ""
	if t.Err != nil {
		broken = "its ticket.yml can't be used"
	}
	if !t.Active {
		inactive = "not the active ticket"
	}
	use := "Switch to " + t.Name
	if t.Active {
		use = "Apply " + t.Name + " again, resetting its databases"
	}
	return []menuAction{
		{"enter", use, broken},
		{"u", "Start what " + t.Name + " runs", inactive},
		{"s", "Stop what " + t.Name + " runs", inactive},
		{"e", "Choose the repos it changes and runs", broken},
		{"p", "Push its branches and open pull requests", broken},
		{"d", "Close " + t.Name, ""},
		{"t", "Start a new ticket", ""},
		{"n", "Add a repo", ""},
		{"f", "Refresh", ""},
	}
}

// What a ticket does with a repo or service, in the form.
const (
	useNone = iota
	useChange
	useRun
	useBranchOnly
	useSkip
)

var useLabels = map[int]string{
	useNone:       "",
	useChange:     "change and run",
	useRun:        "run, unchanged",
	useBranchOnly: "change, don't run",
	useSkip:       "leave out",
}

// ticketForm is the dashboard's form for `neptuno ticket new` and `edit`.
type ticketForm struct {
	// editing is the ticket being edited, or "" for a new one.
	editing string
	active  bool
	name    string
	branch  string
	rows    []orchestrate.ServiceStatus
	use     map[string]int
	// row is the field the cursor is on: the name and branch for a new
	// ticket, then the repos and services, then the button.
	row int
	err string
	// sent is the ticket being saved, whose output then shows.
	sent string
}

// openTicketForm shows the form, for a new ticket when t is nil.
func (m *dashboard) openTicketForm(t *orchestrate.TicketInfo) {
	f := &ticketForm{use: map[string]int{}}
	for _, r := range m.rows {
		if r.Name != "proxy" {
			f.rows = append(f.rows, r)
		}
	}
	if t != nil {
		f.editing, f.active, f.name, f.branch = t.Name, t.Active, t.Name, t.Branch
		for _, n := range t.Change {
			f.use[n] = useChange
		}
		for _, n := range t.BranchOnly() {
			f.use[n] = useBranchOnly
		}
		for _, n := range t.Extra() {
			f.use[n] = useRun
		}
		for _, n := range t.Without {
			f.use[n] = useSkip
		}
	}
	m.ticketForm = f
}

// texts is how many text fields the form starts with.
func (f *ticketForm) texts() int {
	if f.editing != "" {
		return 0
	}
	return 2
}

func (f *ticketForm) submitRow() int { return f.texts() + len(f.rows) }

// with lists the names used in one of the given ways. It includes names the
// lists no longer show, so editing doesn't drop them.
func (f *ticketForm) with(uses ...int) []string {
	var out []string
	for name, u := range f.use {
		if slices.Contains(uses, u) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// args is the command line the form stands for.
func (f *ticketForm) args() []string {
	change := f.with(useChange, useBranchOnly)
	var args []string
	flag := func(name string, list []string) {
		if len(list) > 0 || f.editing != "" {
			args = append(args, "--"+name+"="+strings.Join(list, ","))
		}
	}
	if f.editing != "" {
		args = []string{"ticket", "edit", f.editing}
		flag("change", change)
	} else {
		args = append([]string{"ticket", "new", strings.TrimSpace(f.name)}, change...)
		if b := strings.TrimSpace(f.branch); b != "" {
			args = append(args, "--branch="+b)
		}
	}
	flag("run", f.with(useRun))
	flag("branch-only", f.with(useBranchOnly))
	flag("without", f.with(useSkip))
	return args
}

// ticketFormKey handles a key while the form is open.
func (m *dashboard) ticketFormKey(msg tea.KeyMsg) tea.Cmd {
	f := m.ticketForm
	key := msg.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	if f.sent != "" {
		if key == "esc" || key == "q" {
			m.ticketForm = nil
		}
		return nil
	}
	f.err = ""
	switch key {
	case "esc":
		m.ticketForm = nil
		return nil
	case "up", "shift+tab":
		f.row = max(0, f.row-1)
		return nil
	case "down", "tab":
		f.row = min(f.submitRow(), f.row+1)
		return nil
	case "ctrl+s":
		return m.submitTicket()
	}
	switch {
	case f.row < f.texts():
		text := []*string{&f.name, &f.branch}[f.row]
		switch {
		case key == "enter":
			f.row++
		case key == "backspace" && *text != "":
			r := []rune(*text)
			*text = string(r[:len(r)-1])
		case key == "ctrl+u":
			*text = ""
		case msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace:
			*text += strings.TrimSpace(string(msg.Runes))
		}
	case f.row < f.submitRow():
		r := f.rows[f.row-f.texts()]
		order := []int{useNone, useRun, useSkip}
		if r.Repo {
			order = []int{useNone, useChange, useRun, useBranchOnly, useSkip}
		}
		step := 0
		switch key {
		case " ", "x", "enter", "right", "l":
			step = 1
		case "left", "h":
			step = -1
		}
		at := max(0, slices.Index(order, f.use[r.Name]))
		f.use[r.Name] = order[(at+step+len(order))%len(order)]
	case key == "enter":
		return m.submitTicket()
	}
	return nil
}

// submitTicket checks the form and runs its command in the background.
func (m *dashboard) submitTicket() tea.Cmd {
	f := m.ticketForm
	name := strings.TrimSpace(f.name)
	switch {
	case f.editing == "" && ticket.CheckName(name) != nil:
		f.err, f.row = ticket.CheckName(name).Error(), 0
		if name == "" {
			f.err = "Give the ticket a name, such as ABC-123."
		}
		return nil
	case f.editing == "" && slices.ContainsFunc(m.tickets, func(t orchestrate.TicketInfo) bool { return t.Name == name }):
		f.err, f.row = "There is a ticket "+name+" already.", 0
		return nil
	case len(f.with(useChange, useBranchOnly)) == 0:
		f.err, f.row = "Choose a repo to change, with space.", f.texts()
		return nil
	}
	verb := "ticket new "
	if f.editing != "" {
		verb = "ticket edit "
	}
	cmd := m.run(verb+name, []string{ticketAction(name)}, f.args()...)
	if cmd != nil {
		f.sent = name
	}
	return cmd
}

// ticketDone closes the form once its ticket is saved, and has the cursor
// move to it.
func (m *dashboard) ticketDone(a *action) {
	f := m.ticketForm
	if f == nil || f.sent == "" || m.actions[ticketAction(f.sent)] != a || a.err != nil {
		return
	}
	m.focusTicket, m.tab, m.ticketForm = f.sent, tabInfo, nil
	if f.active {
		m.message = "saved; press enter to apply it"
	}
}

// ticketFormView is the form, in place of the right panel's tab. It scrolls
// itself so that the cursor shows in height lines.
func (m *dashboard) ticketFormView(height int) string {
	f := m.ticketForm
	if f.sent != "" {
		text := strings.Split(m.actionText(ticketAction(f.sent)), "\n")
		if len(text) > addTail+1 {
			text = append(text[:1], text[len(text)-addTail:]...)
		}
		lines := append([]string{nameStyle.Render("Saving " + f.sent)}, text...)
		return strings.Join(append(lines, "", labelStyle.Render("esc hides this; the command keeps running.")), "\n")
	}
	var lines []string
	at := 0
	cursor := func(row int) string {
		if f.row == row {
			at = len(lines)
			return cursorStyle.Render("> ")
		}
		return "  "
	}
	if f.editing != "" {
		lines = append(lines, nameStyle.Render("Edit ticket "+f.editing), "")
	} else {
		lines = append(lines, nameStyle.Render("New ticket"), "")
		field := func(row int, label, value, hint string) {
			v := value
			if f.row == row {
				v += cursorStyle.Render("▏")
			}
			if value == "" {
				v += labelStyle.Render(hint)
			}
			lines = append(lines, cursor(row)+labelStyle.Render(fmt.Sprintf("%-9s", label))+v)
		}
		field(0, "Name", f.name, "such as ABC-123")
		field(1, "Branch", f.branch, "optional: if not the ticket's name")
		lines = append(lines, "")
	}
	width := 0
	for _, r := range f.rows {
		width = max(width, len(r.Name))
	}
	for i, r := range f.rows {
		if i == 0 || f.rows[i-1].Repo != r.Repo {
			head := "Services"
			if r.Repo {
				head = "Repos"
			}
			lines = append(lines, "  "+labelStyle.Render(head+" (space changes what the ticket does with it)"))
		}
		label := useLabels[f.use[r.Name]]
		switch f.use[r.Name] {
		case useNone:
			label = labelStyle.Render("—")
		case useChange, useBranchOnly:
			label = okStyle.Render(label)
		case useSkip:
			label = warnStyle.Render(label)
		}
		lines = append(lines, cursor(f.texts()+i)+r.Name+strings.Repeat(" ", width-len(r.Name))+"  "+label)
	}
	button := "[ Create ticket ]"
	if f.editing != "" {
		button = "[ Save ]"
	}
	lines = append(lines, "")
	mark := cursor(f.submitRow())
	if f.row == f.submitRow() {
		button = selectedRow.Render(button)
	}
	lines = append(lines, mark+button)
	foot := []string{"", labelStyle.Render("Runs: neptuno " + strings.Join(f.args(), " "))}
	if f.err != "" {
		foot = append([]string{"", errStyle.Render(f.err)}, foot...)
	}
	if room := max(1, height-len(foot)); height > 0 && len(lines) > room {
		start := min(max(0, at-room+2), len(lines)-room)
		lines = lines[start : start+room]
	}
	return strings.Join(append(lines, foot...), "\n")
}
