package tui

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"github.com/robertoplancarte/neptuno/internal/orchestrate"
)

// listSearch is a vim-style search in one of the left-hand lists: / opens
// it, typing moves the cursor to the first match, enter keeps it so n and
// N move to the next and previous match, and esc drops it.
type listSearch struct {
	// section is the list it searches.
	section int
	// query is what was typed, and typing says the prompt is still open.
	query  string
	typing bool
	// origin is where the cursor was when / opened the prompt: typing
	// searches from there, and esc goes back to it.
	origin int
	// prev is the search the prompt replaced, which esc brings back and an
	// empty enter repeats.
	prev *listSearch
}

// sortRows puts the repos first, then the other services, each by name.
func sortRows(rows []orchestrate.ServiceStatus) {
	slices.SortStableFunc(rows, func(a, b orchestrate.ServiceStatus) int {
		if a.Repo != b.Repo {
			if a.Repo {
				return -1
			}
			return 1
		}
		return compareNames(a.Name, b.Name)
	})
}

// sortVolumes orders the volumes by name.
func sortVolumes(vols []orchestrate.Volume) {
	slices.SortStableFunc(vols, func(a, b orchestrate.Volume) int { return compareNames(a.Name, b.Name) })
}

// compareNames orders names alphabetically, ignoring case.
func compareNames(a, b string) int {
	return cmp.Or(cmp.Compare(strings.ToLower(a), strings.ToLower(b)), cmp.Compare(a, b))
}

// itemName is the name the search matches for row i of the left-hand lists.
func (m *dashboard) itemName(i int) string {
	switch {
	case i < len(m.rows):
		return m.rows[i].Name
	case i < len(m.rows)+len(m.volumes):
		return m.volumes[i-len(m.rows)].Name
	}
	if items := m.traceItems(); i-len(m.rows)-len(m.volumes) < len(items) {
		it := items[i-len(m.rows)-len(m.volumes)]
		if it.trace == nil {
			return folderName(it.folder)
		}
		return traceTest(*it.trace) + " " + folderName(it.folder)
	}
	return ""
}

// matches says whether name holds query. Like vim's smartcase, a query in
// lower case ignores case, and one with a capital letter doesn't.
func matches(name, query string) bool {
	if query == "" {
		return false
	}
	if strings.IndexFunc(query, unicode.IsUpper) < 0 {
		name = strings.ToLower(name)
	}
	return strings.Contains(name, query)
}

// findMatch is the next row of section, from row start in direction dir (1
// down, -1 up) and wrapping around, whose name holds query: start itself
// counts when inclusive. wrapped says the search went past the list's end.
func (m *dashboard) findMatch(section int, query string, start, dir int, inclusive bool) (row int, wrapped, found bool) {
	var list []int
	for i := 0; i < m.total(); i++ {
		if m.section(i) == section {
			list = append(list, i)
		}
	}
	if len(list) == 0 {
		return 0, false, false
	}
	// pos is where start sits in the list, or where it would go.
	pos := len(list)
	for j, i := range list {
		if i >= start {
			pos = j
			break
		}
	}
	first := pos
	switch {
	case inclusive && pos < len(list) && list[pos] == start:
	case dir > 0 && pos < len(list) && list[pos] == start:
		first = pos + 1
	case dir < 0:
		first = pos - 1
	}
	n := len(list)
	for k := range n {
		j := first + k*dir
		wrapped = j >= n || j < 0
		j = ((j % n) + n) % n
		if matches(m.itemName(list[j]), query) {
			return list[j], wrapped, true
		}
	}
	return 0, false, false
}

// searchSection is the list a search in it would search, or -1 when the
// cursor rests on the empty Repos list.
func (m *dashboard) searchSection() int {
	if m.onAddRepo || m.total() == 0 {
		return -1
	}
	return m.focusSection()
}

// startSearch opens the search prompt in the focused list.
func (m *dashboard) startSearch() {
	s := m.searchSection()
	if s < 0 {
		m.message = "nothing to search yet"
		return
	}
	prev := m.search
	if prev != nil && prev.section != s {
		prev = nil
	}
	m.search = &listSearch{section: s, typing: true, origin: m.cursor, prev: prev}
}

// searchActive says a confirmed search is in the focused list, so n and N
// move between its matches.
func (m *dashboard) searchActive() bool {
	return m.search != nil && !m.search.typing && m.search.section == m.searchSection()
}

// searchKey handles a key while the search prompt is open.
func (m *dashboard) searchKey(key string) {
	s := m.search
	switch key {
	case "esc", "ctrl+c", "ctrl+[":
		m.cursor = s.origin
		m.search = s.prev
		return
	case "enter":
		if s.query == "" {
			// An empty search repeats the last one, as in vim.
			m.cursor, m.search = s.origin, s.prev
			if s.prev != nil {
				m.nextMatch(1)
			}
			return
		}
		if _, _, found := m.findMatch(s.section, s.query, s.origin, 1, true); !found {
			m.cursor, m.search = s.origin, nil
			m.message = warnStyle.Render("pattern not found: " + s.query)
			return
		}
		s.typing, s.prev = false, nil
		return
	case "backspace", "ctrl+h":
		if s.query == "" {
			m.cursor, m.search = s.origin, s.prev
			return
		}
		r := []rune(s.query)
		s.query = string(r[:len(r)-1])
	case "ctrl+u":
		s.query = ""
	case "ctrl+w":
		q := strings.TrimRight(s.query, " ")
		s.query = q[:strings.LastIndex(q, " ")+1]
	default:
		r := []rune(key)
		if len(r) != 1 || !unicode.IsPrint(r[0]) {
			return
		}
		s.query += key
	}
	// Move to the first match as you type, from where the search began.
	m.cursor = s.origin
	if row, _, found := m.findMatch(s.section, s.query, s.origin, 1, true); found {
		m.cursor = row
	}
}

// nextMatch moves to the active search's next match, or the previous one
// when dir is -1.
func (m *dashboard) nextMatch(dir int) {
	s := m.search
	row, wrapped, found := m.findMatch(s.section, s.query, m.cursor, dir, false)
	if !found {
		m.message = warnStyle.Render("pattern not found: " + s.query)
		return
	}
	m.cursor = row
	if wrapped {
		if dir > 0 {
			m.message = warnStyle.Render("search hit BOTTOM, continuing at TOP")
		} else {
			m.message = warnStyle.Render("search hit TOP, continuing at BOTTOM")
		}
	}
}

// searchFound says whether the prompt's query matches anything.
func (m *dashboard) searchFound() bool {
	s := m.search
	_, _, found := m.findMatch(s.section, s.query, s.origin, 1, true)
	return found
}

// searchPrompt is the search as vim's command line shows it, such as /api.
func (m *dashboard) searchPrompt() string {
	s := m.search
	if s == nil {
		return ""
	}
	if !s.typing {
		return keyStyle.Render("/" + s.query)
	}
	prompt := "/" + s.query + "█"
	if s.query != "" && !m.searchFound() {
		return warnStyle.Render(prompt + " no match")
	}
	return prompt
}

// searchTitle is the search shown in its list's title, or "".
func (m *dashboard) searchTitle(section int) string {
	if s := m.search; s != nil && s.section == section {
		if s.typing {
			return "  /" + s.query + "█"
		}
		return "  /" + s.query
	}
	return ""
}
