package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
)

// historyView is a test's past runs, newest first, open in the right panel
// in place of its trace's panel.
type historyView struct {
	repo, test string
	cursor     int
	// between caches the commits from one run's commit to the next's, by
	// "<from>..<to>".
	between map[string][]string
}

// historyKey names a test across its traces and past runs.
func historyKey(t orchestrate.Trace) string { return t.Repo + "\x00" + t.Test }

// testHistory is a test's past runs, newest first.
func (m *dashboard) testHistory(repo, test string) []orchestrate.Trace {
	var out []orchestrate.Trace
	for _, h := range m.history {
		if h.Repo == repo && h.Test == test {
			out = append(out, h)
		}
	}
	return out
}

// openHistory opens t's test's history.
func (m *dashboard) openHistory(t orchestrate.Trace) {
	if len(m.testHistory(t.Repo, t.Test)) == 0 {
		m.message = "no past runs of " + traceTest(t) + " yet; r runs it again and starts its history"
		return
	}
	m.historyOpen = &historyView{repo: t.Repo, test: t.Test, between: map[string][]string{}}
}

// historyKeyPress handles a key while a test's history is open.
func (m *dashboard) historyKeyPress(key string) tea.Cmd {
	h := m.historyOpen
	runs := m.testHistory(h.repo, h.test)
	switch key {
	case "ctrl+c":
		return tea.Quit
	case "esc", "q", "h":
		m.historyOpen = nil
	case "up", "k":
		h.cursor = max(0, h.cursor-1)
	case "down", "j":
		h.cursor = min(len(runs)-1, h.cursor+1)
	case "enter", "o":
		if h.cursor < len(runs) {
			return m.openTrace(runs[h.cursor])
		}
	case "y":
		if h.cursor < len(runs) {
			if err := m.copy(m.traceURL(runs[h.cursor])); err != nil {
				m.message = warnStyle.Render("copy failed: " + err.Error())
			} else {
				m.message = "copied the Trace Viewer link for that run"
			}
		}
	}
	return nil
}

// commitName names a key of a run's Commits: a repo, or the project.
func commitName(key string) string {
	if key == orchestrate.SharedTraces {
		return "project"
	}
	return key
}

// commitKeys are a run's Commits' keys, repos by name, then the project.
func commitKeys(c map[string]orchestrate.Commit) []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		if (a == orchestrate.SharedTraces) != (b == orchestrate.SharedTraces) {
			if a == orchestrate.SharedTraces {
				return 1
			}
			return -1
		}
		return compareNames(a, b)
	})
	return keys
}

// commitLabel names one commit, such as "abc1234 Fix paying (main)
// +uncommitted".
func commitLabel(c orchestrate.Commit) string {
	s := c.Short() + " " + c.Subject
	if c.Branch != "" {
		s += labelStyle.Render(" (" + c.Branch + ")")
	}
	if c.Dirty {
		s += warnStyle.Render(" +uncommitted")
	}
	return s
}

// commitsLabel names a run's commits on one line: its repo's commit, or,
// for a run across repos, each repo's SHA.
func commitsLabel(r orchestrate.Trace) string {
	if len(r.Commits) == 0 {
		return labelStyle.Render("no commit: not in git")
	}
	if c, ok := r.Commits[r.Repo]; ok && len(r.Commits) == 1 {
		return commitLabel(c)
	}
	var parts []string
	dirty := false
	for _, k := range commitKeys(r.Commits) {
		c := r.Commits[k]
		parts = append(parts, commitName(k)+" "+c.Short())
		dirty = dirty || c.Dirty
	}
	s := strings.Join(parts, labelStyle.Render(" · "))
	if dirty {
		s += warnStyle.Render(" +uncommitted")
	}
	return s
}

// commitsBetween are a repo's commits from an older run's commit to a
// newer's, cached.
func (m *dashboard) commitsBetween(h *historyView, repo, from, to string) []string {
	if m.opts.CommitsBetween == nil {
		return nil
	}
	k := repo + " " + from + ".." + to
	if list, ok := h.between[k]; ok {
		return list
	}
	list, err := m.opts.CommitsBetween(repo, from, to)
	if err != nil {
		list = []string{"(" + err.Error() + ")"}
	}
	h.between[k] = list
	return list
}

// historyPanel shows the open history: every run with its result and
// commits, and, for the run under the cursor, its failure and the commits
// each repo gained since the run before it.
func (m *dashboard) historyPanel(width int) string {
	h := m.historyOpen
	runs := m.testHistory(h.repo, h.test)
	h.cursor = min(h.cursor, max(0, len(runs)-1))
	lines := []string{nameStyle.Render("History of " + traceTest(orchestrate.Trace{Test: h.test})), ""}
	for i, r := range runs {
		mark := "  "
		if i == h.cursor {
			mark = cursorStyle.Render("> ")
		}
		changed := strings.Repeat(" ", 13)
		if i+1 < len(runs) && runs[i+1].Result != r.Result {
			changed = warnStyle.Render(fmt.Sprintf("%-13s", "← was "+runs[i+1].Result))
		}
		when := fmt.Sprintf("%-5s", strings.TrimSuffix(relative(m.now().Sub(r.Finished)), " ago"))
		line := mark + labelStyle.Render(when) + " " + resultStyle(r)(fmt.Sprintf("%-9s", resultLabel(r))) + " " + changed + " " + commitsLabel(r)
		lines = append(lines, ansi.Truncate(line, width, "…"))
	}
	if h.cursor < len(runs) {
		r := runs[h.cursor]
		lines = append(lines, "")
		add := func(label, value string) {
			lines = append(lines, labelStyle.Render(fmt.Sprintf("%-11s", label))+value)
		}
		add("Ran", r.Finished.Local().Format("Mon Jan 2 2006 15:04:05")+labelStyle.Render(fmt.Sprintf(" · %.1fs", r.Duration.Seconds())))
		for i, k := range commitKeys(r.Commits) {
			label := ""
			if i == 0 {
				label = "Commits"
			}
			name := ""
			if len(r.Commits) > 1 {
				name = fmt.Sprintf("%-10s", commitName(k))
			}
			add(label, ansi.Truncate(name+commitLabel(r.Commits[k]), max(20, width-11), "…"))
		}
		if r.Failure != "" {
			for i, l := range strings.Split(ansi.Wordwrap(r.Failure, max(20, width-11), ""), "\n") {
				label := ""
				if i == 0 {
					label = "Failure"
				}
				add(label, errStyle.Render(l))
			}
		}
		if h.cursor+1 < len(runs) {
			lines = append(lines, m.changesSince(h, runs[h.cursor+1], r, width)...)
		}
		if why := m.cantOpen(r); why != "" {
			lines = append(lines, "", warningLine(why))
		}
	}
	lines = append(lines, "", labelStyle.Render("↑↓ choose · enter replays that run · y copies its link · esc back"))
	return strings.Join(lines, "\n")
}

// changesSince says what changed in the code from an older run to a newer
// one: the commits each repo gained, or that nothing was committed.
func (m *dashboard) changesSince(h *historyView, older, newer orchestrate.Trace, width int) []string {
	var lines []string
	moved := false
	for _, k := range commitKeys(newer.Commits) {
		was, ok := older.Commits[k]
		now := newer.Commits[k]
		if !ok || was.SHA == now.SHA {
			continue
		}
		moved = true
		name := ""
		if len(newer.Commits) > 1 {
			name = " in " + commitName(k)
		}
		between := m.commitsBetween(h, k, was.SHA, now.SHA)
		if len(between) == 0 {
			lines = append(lines, "", labelStyle.Render("Moved"+name+" from "+was.Short()+" to "+now.Short()+", not a descendant: a rebase or another branch."))
			continue
		}
		lines = append(lines, "", labelStyle.Render(fmt.Sprintf("Commits%s since the run before (%s):", name, was.Short())))
		for _, c := range between {
			lines = append(lines, "  "+ansi.Truncate(c, width-2, "…"))
		}
	}
	if !moved && len(newer.Commits) > 0 {
		lines = append(lines, "", labelStyle.Render("No new commits since the run before; only uncommitted changes can differ."))
	}
	return lines
}

// historySummary is a test's history in a line for its trace's panel, such
// as "✓ ✓ ✗  3 runs", newest first, or "".
func (m *dashboard) historySummary(t orchestrate.Trace) string {
	runs := m.testHistory(t.Repo, t.Test)
	if len(runs) == 0 {
		return ""
	}
	var marks []string
	for i, r := range runs {
		if i == 10 {
			marks = append(marks, labelStyle.Render("…"))
			break
		}
		mark := "·"
		switch {
		case r.Failed():
			mark = "✗"
		case r.Result == "passed":
			mark = "✓"
		}
		marks = append(marks, resultStyle(r)(mark))
	}
	return strings.Join(marks, " ") + labelStyle.Render(fmt.Sprintf("  %d run%s, newest first", len(runs), plural(len(runs))))
}
