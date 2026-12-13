package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// DoctorTool is a tool in the doctor's menu.
type DoctorTool struct {
	Name        string
	Description string
	Required    bool
	Installed   bool
	// Installable says neptuno can install it, with Homebrew; when it
	// can't, Hint says how to.
	Installable bool
	Hint        string
}

// DoctorSetting is a lazygit setting in the doctor's menu.
type DoctorSetting struct {
	ID          string
	Description string
	On          bool
}

// DoctorOptions configures RunDoctor.
type DoctorOptions struct {
	// FirstRun says neptuno opened the menu on its own, the first time it
	// ran on this machine.
	FirstRun bool
	Tools    []DoctorTool
	Settings []DoctorSetting
	// LazygitPath is the lazygit config file the settings go to.
	LazygitPath string
}

// DoctorChoice is what the developer picked: the tools to install, by
// name, and the lazygit settings to have on, by ID.
type DoctorChoice struct {
	Install  []string
	Settings []string
}

type doctorItem struct {
	header string
	tool   *DoctorTool
	set    *DoctorSetting
}

func (it doctorItem) selectable() bool {
	return it.set != nil || it.tool != nil && !it.tool.Installed && it.tool.Installable
}

type doctorMenu struct {
	opts DoctorOptions
	// nameWidth lines up the tools' descriptions.
	nameWidth int
	items     []doctorItem
	cursor    int
	checked   map[int]bool
	done      bool
}

var (
	okMark   = lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Render("✓")
	missMark = lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Render("✗")
)

func newDoctorMenu(opts DoctorOptions) *doctorMenu {
	m := &doctorMenu{opts: opts, checked: map[int]bool{}}
	m.items = append(m.items, doctorItem{header: "Tools"})
	for i := range opts.Tools {
		t := &opts.Tools[i]
		m.nameWidth = max(m.nameWidth, len(t.Name)+len(required(t)))
		m.items = append(m.items, doctorItem{tool: t})
		if !t.Installed && t.Installable {
			m.checked[len(m.items)-1] = true
		}
	}
	if len(opts.Settings) > 0 {
		m.items = append(m.items, doctorItem{header: "lazygit settings, in " + opts.LazygitPath})
		for i := range opts.Settings {
			s := &opts.Settings[i]
			m.items = append(m.items, doctorItem{set: s})
			m.checked[len(m.items)-1] = s.On
		}
	}
	m.cursor = -1
	m.move(1)
	return m
}

func (m *doctorMenu) move(delta int) {
	for i := m.cursor + delta; i >= 0 && i < len(m.items); i += delta {
		if m.items[i].selectable() {
			m.cursor = i
			return
		}
	}
}

// choice is what is checked.
func (m *doctorMenu) choice() DoctorChoice {
	var c DoctorChoice
	for i, it := range m.items {
		switch {
		case !m.checked[i]:
		case it.tool != nil:
			c.Install = append(c.Install, it.tool.Name)
		case it.set != nil:
			c.Settings = append(c.Settings, it.set.ID)
		}
	}
	return c
}

func (m *doctorMenu) Init() tea.Cmd { return nil }

func (m *doctorMenu) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case " ", "x":
		if m.cursor >= 0 {
			m.checked[m.cursor] = !m.checked[m.cursor]
		}
	case "enter":
		m.done = true
		return m, tea.Quit
	case "q", "esc", "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

func (m *doctorMenu) View() string {
	if m.done {
		return ""
	}
	var b strings.Builder
	if m.opts.FirstRun {
		b.WriteString(titleStyle.Render("Welcome to Neptuno") + "\n")
		b.WriteString(helpStyle.Render("Pick the tools to install and how to set up lazygit. `neptuno doctor` brings this back.") + "\n\n")
	} else {
		b.WriteString(titleStyle.Render("Neptuno doctor") + "\n\n")
	}
	for i, it := range m.items {
		if it.header != "" {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(headerStyle.Render(it.header) + "\n")
			continue
		}
		var line string
		switch t := it.tool; {
		case t != nil && t.Installed:
			line = okMark + "   " + m.toolName(t) + helpStyle.Render(t.Description)
		case t != nil && !t.Installable:
			line = missMark + "   " + m.toolName(t) + helpStyle.Render(t.Hint)
		case t != nil:
			line = checkbox(m.checked[i]) + " " + m.toolName(t) + helpStyle.Render(t.Description)
		default:
			line = checkbox(m.checked[i]) + " " + it.set.Description
		}
		if i == m.cursor {
			b.WriteString(cursorStyle.Render("> ") + line + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	quit := "q quit"
	if m.opts.FirstRun {
		quit = "q skip for now"
	}
	b.WriteString("\n" + helpStyle.Render("space toggle · enter install and apply · "+quit) + "\n")
	return b.String()
}

func checkbox(on bool) string {
	if on {
		return "[x]"
	}
	return "[ ]"
}

// required marks a required tool that is missing.
func required(t *DoctorTool) string {
	if t.Required && !t.Installed {
		return " (required)"
	}
	return ""
}

// toolName is the tool's name and whether it is required, padded so the
// descriptions line up.
func (m *doctorMenu) toolName(t *DoctorTool) string {
	pad := strings.Repeat(" ", m.nameWidth-len(t.Name)-len(required(t))+2)
	if r := required(t); r != "" {
		return t.Name + errStyle.Render(r) + pad
	}
	return t.Name + pad
}

// RunDoctor shows the doctor's menu and returns what was picked, or
// ErrCancelled.
func RunDoctor(opts DoctorOptions) (DoctorChoice, error) {
	m := newDoctorMenu(opts)
	if _, err := tea.NewProgram(m).Run(); err != nil {
		return DoctorChoice{}, err
	}
	if !m.done {
		return DoctorChoice{}, ErrCancelled
	}
	return m.choice(), nil
}
