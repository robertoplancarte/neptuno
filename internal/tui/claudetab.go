package tui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/creack/pty"
	"github.com/hinshun/vt10x"
)

// The Project box's Claude tab runs Claude Code in the dashboard itself: in
// a pseudo-terminal whose screen a terminal emulator keeps, and the right
// panel draws. enter, or a click in the panel, hands it the keyboard, and
// ctrl+], or a click anywhere else, takes it back; Claude keeps running while
// the dashboard has the keys, and until it quits.

// claudeRelease is the key that gives the keyboard back to the dashboard
// while Claude has it, as telnet's escape. Claude Code doesn't use it. esc
// does the same, so Claude never sees esc.
const claudeRelease = "ctrl+]"

// claudeReleaseKeys names the keys that give the keyboard back, for help text.
const claudeReleaseKeys = "esc or " + claudeRelease

// claudeCommand is what the Claude tab runs. Tests replace it.
var claudeCommand = defaultClaudeCommand

func defaultClaudeCommand(args ...string) *exec.Cmd { return exec.Command("claude", args...) }

type (
	// claudeOutputMsg says Claude's screen changed.
	claudeOutputMsg struct{ term *claudeTerm }
	// claudeExitMsg says Claude quit.
	claudeExitMsg struct {
		term *claudeTerm
		err  error
	}
)

// claudeTerm is Claude Code running in a pseudo-terminal.
type claudeTerm struct {
	cmd     *exec.Cmd
	pty     *os.File
	vt      vt10x.Terminal
	changed chan struct{}
	done    chan struct{}
	err     error

	mu         sync.Mutex
	cols, rows int
}

// startClaudeTerm starts cmd in dir on a cols by rows pseudo-terminal.
func startClaudeTerm(cmd *exec.Cmd, dir string, cols, rows int) (*claudeTerm, error) {
	cols, rows = max(cols, 20), max(rows, 5)
	cmd.Dir = dir
	cmd.Env = append(claudeEnv(os.Environ()), "TERM=xterm-256color", "COLORTERM=truecolor")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	t := &claudeTerm{
		cmd: cmd, pty: f, cols: cols, rows: rows,
		changed: make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	// The emulator answers the program's queries, such as where the cursor
	// is, through the pseudo-terminal.
	t.vt = vt10x.New(vt10x.WithWriter(f), vt10x.WithSize(cols, rows))
	go t.read()
	return t, nil
}

// claudeEnv is env without the markers a Claude Code session leaves for
// the programs it runs: a dashboard started from one would otherwise start
// Claude as that session's child, which doesn't save its transcript.
func claudeEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_CHILD_SESSION":
			continue
		}
		out = append(out, kv)
	}
	return out
}

// read feeds Claude's output to the emulator until it quits.
func (t *claudeTerm) read() {
	buf := make([]byte, 32*1024)
	var rest []byte
	for {
		n, err := t.pty.Read(buf)
		if n > 0 {
			data := append(rest, buf[:n]...)
			// The emulator leaves a rune split across reads for the next one.
			w, _ := t.vt.Write(data)
			rest = append([]byte(nil), data[w:]...)
			select {
			case t.changed <- struct{}{}:
			default:
			}
		}
		if err != nil {
			break
		}
	}
	t.err = t.cmd.Wait()
	t.pty.Close()
	close(t.done)
}

// wait delivers Claude's next screen change, or its exit. Changes that come
// close together arrive as one, so a burst of output repaints once.
func (t *claudeTerm) wait() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-t.changed:
			time.Sleep(15 * time.Millisecond)
			return claudeOutputMsg{t}
		case <-t.done:
			return claudeExitMsg{t, t.err}
		}
	}
}

func (t *claudeTerm) exited() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

// resize fits the terminal to the panel, which tells Claude to redraw.
func (t *claudeTerm) resize(cols, rows int) {
	cols, rows = max(cols, 20), max(rows, 5)
	t.mu.Lock()
	defer t.mu.Unlock()
	if cols == t.cols && rows == t.rows || t.exited() {
		return
	}
	t.cols, t.rows = cols, rows
	t.vt.Resize(cols, rows)
	_ = pty.Setsize(t.pty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

func (t *claudeTerm) send(b string) {
	if b != "" && !t.exited() {
		_, _ = t.pty.WriteString(b)
	}
}

// stop ends Claude, as closing its terminal window would.
func (t *claudeTerm) stop() {
	if t.exited() {
		return
	}
	if p := t.cmd.Process; p != nil {
		_ = p.Signal(syscall.SIGHUP)
	}
}

// lines draws the screen, with the cursor when Claude has the keyboard.
func (t *claudeTerm) lines(cursor bool) []string {
	t.vt.Lock()
	defer t.vt.Unlock()
	cols, rows := t.vt.Size()
	cur := t.vt.Cursor()
	showCursor := cursor && t.vt.CursorVisible()
	out := make([]string, rows)
	for y := 0; y < rows; y++ {
		var b strings.Builder
		last := ""
		for x := 0; x < cols; x++ {
			g := t.vt.Cell(x, y)
			if showCursor && x == cur.X && y == cur.Y {
				g.Mode ^= glyphReverse
			}
			if sgr := glyphSGR(g); sgr != last {
				b.WriteString("\x1b[0" + sgr + "m")
				last = sgr
			}
			if g.Char == 0 {
				g.Char = ' '
			}
			b.WriteRune(g.Char)
		}
		b.WriteString("\x1b[0m")
		out[y] = strings.TrimRight(b.String(), " ")
	}
	return out
}

// The emulator's glyph attributes, which vt10x doesn't export.
const (
	glyphReverse   = 1 << 0
	glyphUnderline = 1 << 1
	glyphBold      = 1 << 2
	glyphItalic    = 1 << 4
)

// glyphSGR is the SGR parameters, after a reset, that draw g's style.
func glyphSGR(g vt10x.Glyph) string {
	var b strings.Builder
	for _, a := range []struct {
		bit  int16
		code string
	}{{glyphBold, "1"}, {glyphItalic, "3"}, {glyphUnderline, "4"}, {glyphReverse, "7"}} {
		if g.Mode&a.bit != 0 {
			b.WriteString(";" + a.code)
		}
	}
	b.WriteString(colorSGR(g.FG, false))
	b.WriteString(colorSGR(g.BG, true))
	return b.String()
}

func colorSGR(c vt10x.Color, bg bool) string {
	base, ext := 30, "38"
	if bg {
		base, ext = 40, "48"
	}
	switch {
	case c == vt10x.DefaultFG || c == vt10x.DefaultBG || c == vt10x.DefaultCursor:
		return ""
	case c < 8:
		return ";" + strconv.Itoa(base+int(c))
	case c < 16:
		return ";" + strconv.Itoa(base+60+int(c)-8)
	case c < 256:
		return fmt.Sprintf(";%s;5;%d", ext, c)
	default:
		return fmt.Sprintf(";%s;2;%d;%d;%d", ext, c>>16&0xff, c>>8&0xff, c&0xff)
	}
}

// keyBytes is what a terminal sends for k, for a program in appCursor mode
// or not.
func keyBytes(k tea.KeyMsg, appCursor bool) string {
	var s string
	csi := func(final string) string {
		if appCursor {
			return "\x1bO" + final
		}
		return "\x1b[" + final
	}
	switch k.Type {
	case tea.KeyRunes:
		s = string(k.Runes)
		if k.Paste {
			s = "\x1b[200~" + s + "\x1b[201~"
		}
	case tea.KeySpace:
		s = " "
	case tea.KeyUp:
		s = csi("A")
	case tea.KeyDown:
		s = csi("B")
	case tea.KeyRight:
		s = csi("C")
	case tea.KeyLeft:
		s = csi("D")
	case tea.KeyHome:
		s = csi("H")
	case tea.KeyEnd:
		s = csi("F")
	case tea.KeyShiftTab:
		s = "\x1b[Z"
	case tea.KeyPgUp:
		s = "\x1b[5~"
	case tea.KeyPgDown:
		s = "\x1b[6~"
	case tea.KeyDelete:
		s = "\x1b[3~"
	case tea.KeyInsert:
		s = "\x1b[2~"
	case tea.KeyShiftUp:
		s = "\x1b[1;2A"
	case tea.KeyShiftDown:
		s = "\x1b[1;2B"
	case tea.KeyShiftRight:
		s = "\x1b[1;2C"
	case tea.KeyShiftLeft:
		s = "\x1b[1;2D"
	case tea.KeyCtrlUp:
		s = "\x1b[1;5A"
	case tea.KeyCtrlDown:
		s = "\x1b[1;5B"
	case tea.KeyCtrlRight:
		s = "\x1b[1;5C"
	case tea.KeyCtrlLeft:
		s = "\x1b[1;5D"
	case tea.KeyF1:
		s = "\x1bOP"
	case tea.KeyF2:
		s = "\x1bOQ"
	case tea.KeyF3:
		s = "\x1bOR"
	case tea.KeyF4:
		s = "\x1bOS"
	default:
		// Enter, tab, backspace, esc and the ctrl+letter keys are the
		// control codes themselves.
		if k.Type >= 0 && k.Type <= 127 {
			s = string(rune(k.Type))
		}
	}
	if k.Alt && s != "" && !k.Paste {
		s = "\x1b" + s
	}
	return s
}

// claudeNote says why the Claude tab can't start Claude; empty means it can.
func claudeNote() string {
	if claudeCommand().Err != nil {
		return "Claude Code is not installed; see https://claude.com/claude-code"
	}
	return ""
}

// startClaude starts Claude in the project folder, if it isn't running,
// and hands it the keyboard.
func (m *dashboard) startClaude(cols, rows int) tea.Cmd {
	if m.claudeTab != nil && !m.claudeTab.exited() {
		m.claudeFocus = true
		return nil
	}
	if note := claudeNote(); note != "" {
		m.message = note
		return nil
	}
	dir := m.projectDir()
	// The arguments, such as --continue, are for the first Claude only.
	args := m.opts.ClaudeArgs
	m.opts.ClaudeArgs = nil
	if s := m.opts.ClaudeSettings; s != "" && !hasSettings(args) {
		args = append([]string{"--settings", s}, args...)
	}
	t, err := startClaudeTerm(claudeCommand(args...), dir, cols, rows)
	if err != nil {
		m.message = warnStyle.Render("start Claude Code failed: " + err.Error())
		return nil
	}
	m.claudeTab, m.claudeFocus, m.claudeErr = t, true, nil
	return t.wait()
}

// hasSettings says args already give claude its --settings, which it takes
// once.
func hasSettings(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		return a == "--settings" || strings.HasPrefix(a, "--settings=")
	})
}

// claudeSize is the room the right panel gives Claude.
func (m *dashboard) claudeSize() (cols, rows int) {
	_, rightW := panelWidths(m.width)
	return rightW - 2, m.height - 3
}

// claudeKeyMsg sends a key to Claude while it has the keyboard; esc or
// ctrl+] takes the keyboard back.
func (m *dashboard) claudeKeyMsg(k tea.KeyMsg) tea.Cmd {
	if s := k.String(); s == claudeRelease || s == "esc" {
		m.claudeFocus = false
		return nil
	}
	t := m.claudeTab
	t.vt.Lock()
	app := t.vt.Mode()&vt10x.ModeAppCursor != 0
	t.vt.Unlock()
	t.send(keyBytes(k, app))
	return nil
}

// updateClaude handles Claude's screen changes and exit.
func (m *dashboard) updateClaude(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case claudeOutputMsg:
		if msg.term == m.claudeTab {
			return msg.term.wait()
		}
	case claudeExitMsg:
		if msg.term == m.claudeTab {
			m.claudeFocus = false
			m.claudeErr = msg.err
			if msg.err != nil && !errors.Is(msg.err, os.ErrProcessDone) {
				m.message = "Claude Code exited: " + msg.err.Error()
			} else {
				m.message = "Claude Code exited"
			}
		}
	}
	return nil
}

// claudePanel is the Claude tab: Claude's screen while it runs, else how
// to start it.
func (m *dashboard) claudePanel(width, height int) string {
	if t := m.claudeTab; t != nil && !t.exited() {
		t.resize(width, height)
		return strings.Join(t.lines(m.claudeHasKeys()), "\n")
	}
	lines := []string{nameStyle.Render("Claude Code"), ""}
	if m.claudeTab != nil {
		status := "Claude Code exited."
		if m.claudeErr != nil {
			status = "Claude Code exited: " + m.claudeErr.Error()
		}
		lines = append(lines, labelStyle.Render(status), "")
	}
	if note := claudeNote(); note != "" {
		return strings.Join(append(lines, warnStyle.Render(note)), "\n")
	}
	folder := m.opts.Root
	if folder == "" {
		folder = "the project folder"
	}
	return strings.Join(append(lines,
		"Press "+keyStyle.Render("enter")+", or click here, to run Claude Code here, in "+folder+".",
		"",
		"It gets the keyboard; "+keyStyle.Render("esc")+", "+keyStyle.Render(claudeRelease)+" or a click outside it gives it back to the dashboard,",
		"and Claude keeps running in this tab until you quit it or the dashboard.",
		"",
		labelStyle.Render("c from anywhere in the dashboard comes back here."),
	), "\n")
}

// claudeHasKeys says keys go to Claude: it was handed the keyboard, still
// runs, and its tab shows.
func (m *dashboard) claudeHasKeys() bool {
	return m.claudeFocus && m.onProject && m.tab == tabClaude && m.claudeTab != nil && !m.claudeTab.exited()
}
