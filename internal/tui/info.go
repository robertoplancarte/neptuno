package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/robertoplancarte/neptuno/internal/mcp"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/robertoplancarte/neptuno/internal/proxy"
)

// The details title each group with an icon and a word. The icons are plain
// Unicode, one column wide, so they need no icon font.
const (
	titleURL       = "↗ URL"
	titlePorts     = "↗ Ports"
	titleProcesses = "▸ Processes"
	titleGit       = "◆ Git"
	titleEnv       = "≡ Env"
	titleDepends   = "→ Depends on"
	titleVolumes   = "▤ Volumes"
	titleMCP       = "⇄ MCP"
	titleClaude    = claudeIcon + " Claude"
	titleRepos     = "◆ Repos"
	titleServices  = "◇ Services"
	titleClients   = "⇄ MCP set up"
	titleFolder    = "▤ Folder"
	titleSession   = "▸ Session"

	iconDirty = "±"

	// infoTitleWidth is the width of the title column.
	infoTitleWidth = 14
)

// infoLines builds a row's details: groups of values, each with a
// title, with a blank line between them.
type infoLines struct {
	lines []string
	width int // wraps text values; 0 leaves them whole
	gap   bool
}

// group starts a new group. A group nothing is added to leaves no gap.
func (l *infoLines) group() { l.gap = len(l.lines) > 0 }

func (l *infoLines) line(s string) {
	if l.gap {
		l.lines = append(l.lines, "")
		l.gap = false
	}
	l.lines = append(l.lines, s)
}

// add adds a value, with its title in the column before it.
func (l *infoLines) add(title, value string) {
	pad := strings.Repeat(" ", infoTitleWidth-ansi.StringWidth(title))
	if icon, word, ok := strings.Cut(title, " "); ok {
		title = keyStyle.Render(icon) + " " + labelStyle.Render(word)
	}
	l.line(title + pad + value)
}

// text adds an unstyled value, wrapped under itself when it is too long.
func (l *infoLines) text(title, value string) {
	if w := l.width - infoTitleWidth; w >= 20 {
		value = ansi.Wrap(value, w, "")
	}
	for _, v := range strings.Split(value, "\n") {
		l.add(title, v)
		title = ""
	}
}

// details describes the row under the cursor, for a panel of width columns.
func (m *dashboard) details(r orchestrate.ServiceStatus, width int) string {
	l := &infoLines{width: width}

	head := nameStyle.Render(r.Name) + "  " + stateStyle(r).Render(m.stateLabel(r))
	if r.RunMode == "host" {
		head += labelStyle.Render(" on the host")
	}
	if r.Health != "" {
		head += labelStyle.Render(" · " + r.Health)
	}
	if r.Container != "" && r.Container != "running" && r.Container != r.State() {
		head += labelStyle.Render(" · container " + r.Container)
	}
	l.line(head)

	l.group()
	m.progressLines(r, func(label, value string) {
		if label != "" && label != "Up" {
			value = labelStyle.Render(label+" ") + value
		}
		l.add("", value)
	})

	l.group()
	title := titleClaude
	for _, since := range r.ClaudeSince {
		l.add(title, claudeStyle.Render("working")+labelStyle.Render(" for "+elapsed(m.now().Sub(since))))
		title = ""
	}

	l.group()
	for _, w := range r.Warnings {
		l.line(warningLine(w))
	}

	l.group()
	title = titleURL
	for _, u := range r.URLs {
		l.add(title, hyperlink(u))
		title = ""
	}
	if len(r.Ports) > 0 && r.Repo {
		l.text(titlePorts, strings.Join(r.Ports, ", "))
	}

	l.group()
	title = titleProcesses
	for _, p := range r.Processes {
		l.add(title, processLabel(p))
		title = ""
	}

	if r.Repo {
		l.group()
		m.gitLines(r, l)
		l.group()
		l.add(titleEnv, envList(r, " · "))
	}
	if len(r.DependsOn) > 0 {
		l.text(titleDepends, strings.Join(r.DependsOn, ", "))
	}
	if vols := m.volumesFor(r.Name); len(vols) > 0 {
		l.text(titleVolumes, strings.Join(vols, ", "))
	}

	l.group()
	title = titleMCP
	for _, srv := range r.MCP {
		if srv.HostURL == "" {
			l.add(title, srv.ID()+"  "+labelStyle.Render("no Caddyfile site"))
		} else {
			l.add(title, serverLabel(r, srv.ID()))
			l.add("", hyperlink(proxy.Link{URL: srv.HostURL}))
		}
		if srv.ContainerURL != "" {
			l.add("", srv.ContainerURL+labelStyle.Render("  in containers"))
		}
		title = ""
	}
	return strings.Join(l.lines, "\n") + "\n"
}

// processLabel is a process with a dot for its state, which is spelled out
// only when it isn't running.
func processLabel(p orchestrate.ProcessStatus) string {
	if p.Status == "running" {
		return okStyle.Render("●") + " " + p.Name
	}
	return errStyle.Render("○") + " " + p.Name + "  " + errStyle.Render(p.Status)
}

// serverLabel is an MCP server with a dot for its health, which is spelled
// out only when it doesn't answer.
func serverLabel(r orchestrate.ServiceStatus, id string) string {
	h, checked := r.MCPHealth[id]
	switch {
	case !r.Running() || !checked:
		return labelStyle.Render("○") + " " + id + "  " + healthLabel(r, id)
	case h == mcp.Up:
		return okStyle.Render("●") + " " + id
	case h == mcp.NotFound:
		return warnStyle.Render("●") + " " + id + "  " + warnStyle.Render("nothing at this path")
	}
	return errStyle.Render("●") + " " + id + "  " + errStyle.Render("not answering")
}

// gitLines says what a repo has checked out.
func (m *dashboard) gitLines(r orchestrate.ServiceStatus, l *infoLines) {
	g := r.Git
	if g == nil {
		l.text(titleGit, "repos/"+r.Name+" is not checked out")
		return
	}
	branch := g.Branch
	if g.Dirty {
		branch += " " + warnStyle.Render(iconDirty)
	}
	l.add(titleGit, branch)
	l.text("", g.Commit+"  "+g.Subject)
	by := g.Author
	if !g.Date.IsZero() {
		by += ", " + relative(m.now().Sub(g.Date))
	}
	l.add("", labelStyle.Render(by))
}

// dropBlank removes the blank lines, for a panel too short for them.
func dropBlank(lines []string) []string {
	var out []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}
