package tui

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/robertoplancarte/neptuno/internal/proxy"
	"github.com/robertoplancarte/neptuno/internal/scaffold"
)

// tracesMsg carries the Playwright traces of the repos that use Playwright,
// once loaded.
type tracesMsg struct {
	list []orchestrate.Trace
	err  error
}

// loadTraces lists the traces off the UI goroutine.
func (m *dashboard) loadTraces() tea.Cmd {
	list := m.opts.Traces
	if list == nil {
		return nil
	}
	return func() tea.Msg {
		traces, err := list()
		return tracesMsg{traces, err}
	}
}

// traceItem is one row of the Traces list: a folder, holding the traces of
// one repo or of the tests that span repos, or, when trace is set, one of
// the traces in it.
type traceItem struct {
	// folder is the repo, or orchestrate.SharedTraces.
	folder string
	trace  *orchestrate.Trace
	// count and failed sum up a folder's traces.
	count, failed int
}

// sharedFolder is the shared traces' folder name in the Traces list.
const sharedFolder = "shared"

// folderName is how the Traces list names a folder.
func folderName(folder string) string {
	if folder == orchestrate.SharedTraces {
		return sharedFolder
	}
	return folder
}

// setTraces takes a new list of traces, keeping the cursor on the trace or
// folder it was on.
func (m *dashboard) setTraces(msg tracesMsg) {
	before, on := m.currentTraceItem()
	m.traces, m.tracesErr = msg.list, msg.err
	if on {
		for i, it := range m.traceItems() {
			same := it.folder == before.folder && (it.trace == nil) == (before.trace == nil)
			if same && it.trace != nil {
				same = it.trace.File == before.trace.File
			}
			if same {
				m.cursor = len(m.rows) + len(m.volumes) + i
				break
			}
		}
	}
	m.clampCursor()
}

// showTraces says whether the dashboard has a Traces list: only when a repo
// uses Playwright, since only browser-driven tests leave traces, or when
// tests that span repos left some.
func (m *dashboard) showTraces() bool {
	if m.opts.Traces == nil {
		// `neptuno status` doesn't look for traces.
		return false
	}
	for _, r := range m.rows {
		if r.Repo && slices.Contains(r.DependsOn, orchestrate.PlaywrightService) {
			return true
		}
	}
	return slices.ContainsFunc(m.traces, orchestrate.Trace.Shared)
}

// traceItems are the rows the Traces list shows: a folder per repo with
// traces, by name, then the shared one, each followed by its traces,
// newest first, unless it is collapsed.
func (m *dashboard) traceItems() []traceItem {
	if !m.showTraces() {
		return nil
	}
	byFolder := map[string][]int{}
	var folders []string
	for i, t := range m.traces {
		if _, seen := byFolder[t.Repo]; !seen {
			folders = append(folders, t.Repo)
		}
		byFolder[t.Repo] = append(byFolder[t.Repo], i)
	}
	slices.SortFunc(folders, func(a, b string) int {
		if (a == orchestrate.SharedTraces) != (b == orchestrate.SharedTraces) {
			if a == orchestrate.SharedTraces {
				return 1
			}
			return -1
		}
		return compareNames(a, b)
	})
	var items []traceItem
	for _, f := range folders {
		head := traceItem{folder: f, count: len(byFolder[f])}
		for _, i := range byFolder[f] {
			if m.traces[i].Failed() {
				head.failed++
			}
		}
		items = append(items, head)
		if m.collapsed[f] {
			continue
		}
		for _, i := range byFolder[f] {
			items = append(items, traceItem{folder: f, trace: &m.traces[i]})
		}
	}
	return items
}

// currentTraceItem is the Traces list's row under the cursor, if it is on
// one.
func (m *dashboard) currentTraceItem() (traceItem, bool) {
	list := m.traceItems()
	i := m.cursor - len(m.rows) - len(m.volumes)
	if m.onAddRepo || i < 0 || i >= len(list) {
		return traceItem{}, false
	}
	return list[i], true
}

// currentTrace is the trace under the cursor, if it is on one.
func (m *dashboard) currentTrace() (orchestrate.Trace, bool) {
	it, ok := m.currentTraceItem()
	if !ok || it.trace == nil {
		return orchestrate.Trace{}, false
	}
	return *it.trace, true
}

// currentTraceFolder is the Traces list's folder under the cursor, if it is
// on one.
func (m *dashboard) currentTraceFolder() (traceItem, bool) {
	it, ok := m.currentTraceItem()
	return it, ok && it.trace == nil
}

// toggleFolder opens or closes a folder of the Traces list, with the
// cursor staying on it.
func (m *dashboard) toggleFolder(folder string) {
	m.collapsed[folder] = !m.collapsed[folder]
	for i, it := range m.traceItems() {
		if it.trace == nil && it.folder == folder {
			m.cursor = len(m.rows) + len(m.volumes) + i
			break
		}
	}
	m.clampCursor()
}

// folderKey handles the keys that act on the folder under the cursor. It
// reports whether it handled key.
func (m *dashboard) folderKey(it traceItem, key string) (tea.Cmd, bool) {
	switch key {
	case "enter", "o", " ":
		m.toggleFolder(it.folder)
		return nil, true
	case "f":
		return m.refresh(), true
	case "u", "s", "r", "e", "c", "m", "x", "y":
		m.message = "that key works on repos, services and traces; enter opens or closes a folder"
		return nil, true
	}
	return nil, false
}

// sections is how many lists the left side has.
func (m *dashboard) sections() int {
	if m.showTraces() {
		return 4
	}
	return 3
}

// traceURL is where the playwright service's Trace Viewer opens t: at the
// playwright service's site, as the Caddyfile and the proxy's published
// port make it.
func (m *dashboard) traceURL(t orchestrate.Trace) string {
	site := scaffold.PlaywrightURL
	for _, r := range m.rows {
		if r.Name == orchestrate.PlaywrightService {
			for _, l := range r.URLs {
				if !l.Pattern && strings.Contains(l.URL, "playwright.localhost") {
					site = l.URL
					break
				}
			}
		}
	}
	return scaffold.TraceViewerURL(site, t.Repo, t.File)
}

// playwrightDown says why the Trace Viewer can't open now, or "" when the
// playwright service is running, or not listed.
func (m *dashboard) playwrightDown() string {
	for _, r := range m.rows {
		if r.Name == orchestrate.PlaywrightService && !r.Running() {
			return "the playwright service is " + r.State() + "; start it (u on it in Services) to open traces"
		}
	}
	return ""
}

// traceKey handles the keys that act on the trace under the cursor. It
// reports whether it handled key.
func (m *dashboard) traceKey(t orchestrate.Trace, key string) (tea.Cmd, bool) {
	switch key {
	case "enter", "o":
		return m.openTrace(t), true
	case "y":
		if err := m.copy(m.traceURL(t)); err != nil {
			m.message = warnStyle.Render("copy failed: " + err.Error())
		} else {
			m.message = "copied the Trace Viewer link for " + t.Test
		}
		return nil, true
	case "f":
		return m.refresh(), true
	case "u", "s", "r", "e", "c", "m", " ", "x":
		m.message = "that key works on repos and services; enter opens a trace"
		return nil, true
	}
	return nil, false
}

// openTrace opens a trace in the Trace Viewer, in the browser.
func (m *dashboard) openTrace(t orchestrate.Trace) tea.Cmd {
	if why := m.playwrightDown(); why != "" {
		m.message = warnStyle.Render(why)
		return nil
	}
	open, url := m.opts.OpenURL, m.traceURL(t)
	if open == nil {
		open = openInBrowser
	}
	m.message = "opening " + t.Test + " in the Trace Viewer…"
	return func() tea.Msg {
		if err := open(url); err != nil {
			return doneMsg{"open the trace (" + url + ")", err}
		}
		return nil
	}
}

// openInBrowser opens url in the default browser.
func openInBrowser(url string) error {
	name, args := "xdg-open", []string{url}
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
	}
	return exec.Command(name, args...).Start()
}

// traceCells is a trace's columns in the left panel, indented under its
// folder.
func (m *dashboard) traceCells(t orchestrate.Trace) []string {
	return []string{"  " + traceTest(t), resultLabel(t), strings.TrimSuffix(relative(m.now().Sub(t.Finished)), " ago")}
}

// folderLine is a folder's row in the Traces list, such as
// "▾ shop  3 traces, 1 failed".
func folderLine(it traceItem, open bool) (name, summary string) {
	arrow := "▾ "
	if !open {
		arrow = "▸ "
	}
	summary = fmt.Sprintf("%d trace", it.count)
	if it.count != 1 {
		summary += "s"
	}
	if it.failed > 0 {
		summary += fmt.Sprintf(", %d failed", it.failed)
	}
	return arrow + folderName(it.folder) + "/", summary
}

// traceRows renders the Traces list's rows, unstyled but for the results
// and failure counts, and widened to the same columns.
func (m *dashboard) traceRows(items []traceItem) []string {
	var cells [][]string
	for _, it := range items {
		if it.trace != nil {
			cells = append(cells, m.traceCells(*it.trace))
		}
	}
	widths := columnWidths(cells)
	rows := make([]string, len(items))
	for j, it := range items {
		if it.trace == nil {
			name, summary := folderLine(it, !m.collapsed[it.folder])
			if it.failed > 0 {
				i := strings.Index(summary, ", ")
				summary = summary[:i+2] + errStyle.Render(summary[i+2:])
			}
			rows[j] = nameStyle.Render(name) + "  " + labelStyle.Render(summary)
			continue
		}
		c := m.traceCells(*it.trace)
		line := formatRow(c, widths)
		rows[j] = strings.Replace(line, c[1], resultStyle(*it.trace)(c[1]), 1)
	}
	return rows
}

// traceTest is the test's name without the test_ prefix Rails adds, such
// as CheckoutTest#paying_by_card.
func traceTest(t orchestrate.Trace) string {
	return strings.Replace(t.Test, "#test_", "#", 1)
}

func resultLabel(t orchestrate.Trace) string {
	switch {
	case t.Failed():
		return "✗ " + t.Result
	case t.Result == "passed":
		return "✓ passed"
	case t.Result == "":
		return "· trace"
	}
	return "· " + t.Result
}

func resultStyle(t orchestrate.Trace) func(...string) string {
	switch {
	case t.Failed():
		return errStyle.Render
	case t.Result == "passed":
		return okStyle.Render
	}
	return headerStyle.Render
}

// noTraces is the empty Traces list's line.
const noTraces = "none yet: failed system tests save one"

// traceLines renders the Traces list, scrolled so the cursor shows.
func (m *dashboard) traceLines(height, width int) []string {
	list := m.traceItems()
	switch {
	case m.tracesErr != nil && len(list) == 0:
		return []string{errStyle.Render(m.tracesErr.Error())}
	case len(list) == 0:
		return []string{labelStyle.Render(noTraces)}
	}
	rows := m.traceRows(list)
	start := 0
	if j := m.cursor - len(m.rows) - len(m.volumes); j >= height {
		start = j - height + 1
	}
	var lines []string
	for j := start; j < len(rows) && len(lines) < height; j++ {
		if len(m.rows)+len(m.volumes)+j == m.cursor {
			plain := ansi.Truncate("  "+ansi.Strip(rows[j]), width, "…")
			lines = append(lines, selectedRow.Render(plain+strings.Repeat(" ", max(0, width-lipgloss.Width(plain)))))
			continue
		}
		lines = append(lines, "  "+rows[j])
	}
	return lines
}

// traceTitle is the right panel's title for a trace: its panel and the
// Actions tab, which [ and ] switch between.
func (m *dashboard) traceTitle() string {
	if m.tab == tabActions {
		return labelStyle.Render("Trace │ ") + tabActive.Render("Actions")
	}
	return tabActive.Render("Trace") + labelStyle.Render(" │ Actions")
}

// tracePanel describes the trace under the cursor and how to open it.
func (m *dashboard) tracePanel(t orchestrate.Trace, width int) string {
	var lines []string
	add := func(label, value string) {
		lines = append(lines, labelStyle.Render(fmt.Sprintf("%-11s", label))+value)
	}
	lines = append(lines, nameStyle.Render(traceTest(t)), "")
	if t.Shared() {
		add("Folder", sharedFolder+labelStyle.Render(" (tests that span repos)"))
	} else {
		add("Repo", t.Repo)
	}
	if t.Result != "" {
		add("Result", resultStyle(t)(resultLabel(t)))
	}
	when := t.Finished.Local().Format("Mon Jan 2 2006 15:04:05") + " (" + relative(m.now().Sub(t.Finished)) + ")"
	if t.Duration > 0 {
		when += labelStyle.Render(fmt.Sprintf(" · ran %.1fs", t.Duration.Seconds()))
	}
	add("Finished", when)
	if t.Location != "" {
		add("Test", t.Location)
	}
	if t.Failure != "" {
		for i, l := range strings.Split(ansi.Wordwrap(t.Failure, max(20, width-11), ""), "\n") {
			label := ""
			if i == 0 {
				label = "Failure"
			}
			add(label, errStyle.Render(l))
		}
	}
	add("File", filepath.ToSlash(filepath.Join(orchestrate.TracesFolder(t.Repo), t.File)))
	add("Size", byteSize(t.Size))
	lines = append(lines, "")
	if why := m.playwrightDown(); why != "" {
		lines = append(lines, warningLine(why), "")
	}
	lines = append(lines,
		keyStyle.Render("enter")+" opens it in Playwright's Trace Viewer, in your browser:",
		"  "+hyperlink(proxy.Link{URL: m.traceURL(t)}),
		keyStyle.Render("y")+" copies that link.",
		"",
		labelStyle.Render("Step through each action with its screenshot, the DOM before and"),
		labelStyle.Render("after, console output and network calls."))
	if t.Shared() {
		return strings.Join(lines, "\n")
	}
	if t.Location != "" {
		lines = append(lines, "", labelStyle.Render("Run it again:"),
			"  neptuno exec "+t.Repo+" -- bin/rails test "+t.Location)
	}
	lines = append(lines, "", labelStyle.Render("Failed system tests keep their traces. To keep every test's, run with"),
		labelStyle.Render("PLAYWRIGHT_TRACE=all, such as:"),
		"  neptuno exec "+t.Repo+" -- env PLAYWRIGHT_TRACE=all bin/rails test:system")
	return strings.Join(lines, "\n")
}

// folderPanel describes a folder of the Traces list.
func (m *dashboard) folderPanel(it traceItem) string {
	name, summary := folderLine(it, !m.collapsed[it.folder])
	lines := []string{nameStyle.Render(strings.TrimPrefix(strings.TrimPrefix(name, "▾ "), "▸ ")), ""}
	add := func(label, value string) {
		lines = append(lines, labelStyle.Render(fmt.Sprintf("%-11s", label))+value)
	}
	if it.folder == orchestrate.SharedTraces {
		add("Holds", "the traces of tests that span repos")
	} else {
		add("Repo", it.folder)
	}
	add("Traces", summary)
	add("Folder", filepath.ToSlash(orchestrate.TracesFolder(it.folder)))
	verb := "closes"
	if m.collapsed[it.folder] {
		verb = "opens"
	}
	lines = append(lines, "", keyStyle.Render("enter")+" "+verb+" the folder.")
	if it.folder == orchestrate.SharedTraces {
		lines = append(lines, "",
			labelStyle.Render("Tests that drive more than one repo live in "+orchestrate.SharedTestsDir+"/ and save"),
			labelStyle.Render("their traces to "+filepath.ToSlash(orchestrate.TracesFolder(orchestrate.SharedTraces))+", in subfolders too."))
	}
	return strings.Join(lines, "\n")
}

// repoTraces sums up a repo's traces for its Info tab, or "" for a repo
// that doesn't use Playwright.
func (m *dashboard) repoTraces(r orchestrate.ServiceStatus) string {
	if !r.Repo || !slices.Contains(r.DependsOn, orchestrate.PlaywrightService) {
		return ""
	}
	n, failed := 0, 0
	for _, t := range m.traces {
		if t.Repo == r.Name {
			n++
			if t.Failed() {
				failed++
			}
		}
	}
	if n == 0 {
		return labelStyle.Render("none yet; a failed system test saves one in " + orchestrate.TracesDir)
	}
	s := fmt.Sprintf("%d saved", n)
	if failed > 0 {
		s += ", " + errStyle.Render(fmt.Sprintf("%d failed", failed))
	}
	return s + labelStyle.Render("  (in the Traces list)")
}

// byteSize is a size such as 12 KB.
func byteSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d B", n)
}
