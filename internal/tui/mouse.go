package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/hinshun/vt10x"
)

// The dashboard takes clicks as well as keys. A click on a row, a box or a
// tab moves the cursor or the tab there; one in the Claude tab's panel
// hands Claude the keyboard, and one anywhere else takes it back, as
// ctrl+] does, before doing what it does. The wheel scrolls the panel or
// list under it. Claude gets its own clicks and wheel when it asks for the
// mouse.

// mouseMap is where the last frame drew what, so a click can find it.
type mouseMap struct {
	// leftW and rightW are the panels' widths, and bodyH their height.
	leftW, rightW, bodyH int
	// boxes are the left boxes' heights, top to bottom: the Project box,
	// the Tickets box if it shows, then one per section.
	boxes []int
	// shown are the rows each section's lines show, by section, in order.
	shown map[int]*[]int
	// tabs are the right panel's tabs in its title.
	tabs []tabHit
}

// tabHit is a tab's name in the right panel's title, from column x0 up to
// x1.
type tabHit struct{ x0, x1, tab int }

// shownRows starts the record of the rows section s draws, line by line.
func (m *dashboard) shownRows(s int) *[]int {
	if m.hits.shown == nil {
		m.hits.shown = map[int]*[]int{}
	}
	rows := &[]int{}
	m.hits.shown[s] = rows
	return rows
}

// tabHits finds the tabs in the right panel's title, which the box draws
// from column leftW+3, after its corner, a line and a space. The title
// names the tabs in order, between │s; a volume's or trace's names its
// panel, then Actions.
func (m *dashboard) tabHits(title string, leftW int) []tabHit {
	names := strings.Split(ansi.Strip(title), " │ ")
	var tabs []int
	switch order := m.tabOrder(); len(names) {
	case len(order):
		tabs = order
	case 2:
		tabs = []int{tabInfo, tabActions}
	default:
		return nil
	}
	var hits []tabHit
	x := leftW + 3
	for i, name := range names {
		w := ansi.StringWidth(name)
		hits = append(hits, tabHit{x, x + w, tabs[i]})
		x += w + 3
	}
	return hits
}

// claudeShown says the right panel shows the Claude tab.
func (m *dashboard) claudeShown() bool {
	return m.onProject && m.tab == tabClaude && m.form == nil && m.ticketForm == nil && m.menu == nil
}

// mouse handles a click, a drag or the wheel.
func (m *dashboard) mouse(msg tea.MouseMsg) tea.Cmd {
	h := m.hits
	if h.boxes == nil || msg.Y >= h.bodyH {
		// The compact view, or the key bar: nothing to click.
		return nil
	}
	inRight := msg.X >= h.leftW
	inRightBody := msg.X > h.leftW && msg.X < h.leftW+h.rightW-1 && msg.Y > 0 && msg.Y < h.bodyH-1
	if inRightBody && m.claudeShown() {
		return m.claudeMouse(msg, msg.X-h.leftW-1, msg.Y-1)
	}
	overlay := m.form != nil || m.envs != nil || m.menu != nil || m.ticketForm != nil || m.ask != nil || (m.search != nil && m.search.typing)
	before := m.place()
	switch {
	case tea.MouseEvent(msg).IsWheel():
		up := msg.Button == tea.MouseButtonWheelUp
		if msg.Button != tea.MouseButtonWheelDown && !up {
			return nil
		}
		if inRight {
			// Logs scroll back from the end; the other tabs scroll down.
			step := 3
			if up == (m.tab != tabLogs) {
				step = -3
			}
			m.scroll = max(0, m.scroll+step)
			return nil
		}
		if overlay || m.actionsFocus || m.historyOpen != nil {
			return nil
		}
		key := "down"
		if up {
			key = "up"
		}
		m.message = ""
		_, cmd := m.dispatch(key)
		return m.moved(before, cmd)
	case msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft:
		return nil
	}

	// A click outside Claude takes the keyboard back, as ctrl+] does.
	m.claudeFocus = false
	if overlay {
		return nil
	}
	if msg.Y == 0 && inRight {
		for _, t := range h.tabs {
			if msg.X >= t.x0 && msg.X < t.x1 {
				m.message, m.confirm = "", ""
				m.actionsFocus, m.historyOpen = false, nil
				m.tab = t.tab
				if t.tab == tabClaude && m.claudeTab != nil && !m.claudeTab.exited() {
					m.claudeFocus = true
				}
				return m.moved(before, nil)
			}
		}
		return nil
	}
	if inRight || !m.clickList(msg.Y) {
		return nil
	}
	m.message, m.confirm = "", ""
	m.actionsFocus, m.historyOpen = false, nil
	return m.moved(before, nil)
}

// clickList moves the cursor to what is at line y of the left panel: the
// Project box, or a row of a list. A list's border or blank lines go to the
// list, where its cursor last was. It says whether y holds any of those.
func (m *dashboard) clickList(y int) bool {
	top := 0
	for i, height := range m.hits.boxes {
		if y >= top+height {
			top += height
			continue
		}
		if i == 0 {
			m.selectProject()
			return true
		}
		s := i - 1
		if m.showTickets() {
			s--
			if i == 1 {
				if p, line := m.hits.shown[sectionTickets], y-top-1; p != nil && line >= 0 && line < len(*p) {
					m.ticketCursor = (*p)[line]
				}
				m.selectTickets()
				return true
			}
		}
		var shown []int
		if p := m.hits.shown[s]; p != nil {
			shown = *p
		}
		line := y - top - 1
		switch {
		case line >= 0 && line < len(shown):
			m.onTicket, m.onProject, m.onAddRepo, m.cursor = false, false, false, shown[line]
		case s == sectionRepos && !m.hasRepos():
			// The empty Repos list's one line adds a repo.
			m.onTicket, m.onProject, m.onAddRepo = false, false, true
		case len(shown) > 0:
			m.onTicket, m.onProject, m.onAddRepo, m.cursor = false, false, false, shown[0]
			if i, seen := m.lastIn[s]; seen && i < m.total() && m.section(i) == s {
				m.cursor = i
			}
		default:
			return false
		}
		return true
	}
	return false
}

// claudeMouse handles the mouse in the Claude tab's panel, at column x and
// line y of Claude's screen: a click hands Claude the keyboard, or starts
// it, and Claude gets the mouse itself when it asks for it.
func (m *dashboard) claudeMouse(msg tea.MouseMsg, x, y int) tea.Cmd {
	t := m.claudeTab
	click := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft
	if t == nil || t.exited() {
		if click {
			return m.claude()
		}
		return nil
	}
	if click {
		m.message, m.confirm = "", ""
		m.claudeFocus = true
	}
	t.vt.Lock()
	mode := t.vt.Mode()
	t.vt.Unlock()
	t.send(mouseBytes(msg, x, y, mode))
	return nil
}

// mouseBytes is what a terminal sends a program for msg at column x and
// line y, from 0, in the mouse mode the program asked for: nothing when it
// didn't ask, or for motion it didn't ask for.
func mouseBytes(msg tea.MouseMsg, x, y int, mode vt10x.ModeFlag) string {
	if mode&vt10x.ModeMouseMask == 0 {
		return ""
	}
	var b int
	switch msg.Button {
	case tea.MouseButtonLeft:
		b = 0
	case tea.MouseButtonMiddle:
		b = 1
	case tea.MouseButtonRight:
		b = 2
	case tea.MouseButtonWheelUp:
		b = 64
	case tea.MouseButtonWheelDown:
		b = 65
	case tea.MouseButtonNone:
		b = 3
	default:
		return ""
	}
	switch msg.Action {
	case tea.MouseActionMotion:
		if mode&(vt10x.ModeMouseMotion|vt10x.ModeMouseMany) == 0 {
			return ""
		}
		b += 32
	case tea.MouseActionRelease:
		if mode&vt10x.ModeMouseX10 != 0 {
			return ""
		}
	}
	if msg.Shift {
		b += 4
	}
	if msg.Alt {
		b += 8
	}
	if msg.Ctrl {
		b += 16
	}
	if mode&vt10x.ModeMouseSgr != 0 {
		final := "M"
		if msg.Action == tea.MouseActionRelease {
			final = "m"
		}
		return fmt.Sprintf("\x1b[<%d;%d;%d%s", b, x+1, y+1, final)
	}
	if msg.Action == tea.MouseActionRelease {
		b = 3 | b&^3
	}
	// The legacy encoding can't say columns or lines past 223.
	if x > 222 || y > 222 {
		return ""
	}
	return "\x1b[M" + string([]byte{byte(32 + b), byte(33 + x), byte(33 + y)})
}
