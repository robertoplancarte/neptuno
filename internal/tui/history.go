package tui

import (
	"fmt"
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

// commitLabel names the commit a run was at, such as
// "abc1234 Fix paying (main) +changes".
func commitLabel(c *orchestrate.Commit) string {
	if c == nil {
		return labelStyle.Render("no commit: not in git")
	}
	s := c.Short() + " " + c.Subject
	if c.Branch != "" {
		s += labelStyle.Render(" (" + c.Branch + ")")
	}
	if c.Dirty {
		s += warnStyle.Render(" +uncommitted")
	}
	return s
}

// commitsBetween are the commits from an older run's commit to a newer's,
// cached.
func (m *dashboard) commitsBetween(h *historyView, older, newer orchestrate.Trace) []string {
	if older.Commit == nil || newer.Commit == nil || m.opts.CommitsBetween == nil {
		return nil
	}
	k := older.Commit.SHA + ".." + newer.Commit.SHA
	if list, ok := h.between[k]; ok {
		return list
	}
	list, err := m.opts.CommitsBetween(h.repo, older.Commit.SHA, newer.Commit.SHA)
	if err != nil {
		list = []string{"(" + err.Error() + ")"}
	}
	h.between[k] = list
	return list
}

// historyPanel shows the open history: every run with its result and
// commit, and, for the run under the cursor, its failure and the commits
// since the run before it.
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
		line := mark + labelStyle.Render(when) + " " + resultStyle(r)(fmt.Sprintf("%-9s", resultLabel(r))) + " " + changed + " " + commitLabel(r.Commit)
		lines = append(lines, ansi.Truncate(line, width, "…"))
	}
	if h.cursor < len(runs) {
		r := runs[h.cursor]
		lines = append(lines, "")
		add := func(label, value string) {
			lines = append(lines, labelStyle.Render(fmt.Sprintf("%-11s", label))+value)
		}
		add("Ran", r.Finished.Local().Format("Mon Jan 2 2006 15:04:05")+labelStyle.Render(fmt.Sprintf(" · %.1fs", r.Duration.Seconds())))
		if r.Commit != nil {
			add("Commit", r.Commit.SHA)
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
			older := runs[h.cursor+1]
			between := m.commitsBetween(h, older, r)
			switch {
			case older.Commit == nil || r.Commit == nil:
			case older.Commit.SHA == r.Commit.SHA:
				lines = append(lines, "", labelStyle.Render("Same commit as the run before"+map[bool]string{true: "; only uncommitted changes differ.", false: "."}[r.Commit.Dirty || older.Commit.Dirty]))
			case len(between) == 0:
				lines = append(lines, "", labelStyle.Render("Not a descendant of the run before's commit "+older.Commit.Short()+", such as after a rebase or a switch of branch."))
			default:
				lines = append(lines, "", labelStyle.Render(fmt.Sprintf("Commits since the run before (%s):", older.Commit.Short())))
				for _, c := range between {
					lines = append(lines, "  "+ansi.Truncate(c, width-2, "…"))
				}
			}
		}
		if why := m.cantOpen(r); why != "" {
			lines = append(lines, "", warningLine(why))
		}
	}
	lines = append(lines, "", labelStyle.Render("↑↓ choose · enter replays that run · y copies its link · esc back"))
	return strings.Join(lines, "\n")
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
