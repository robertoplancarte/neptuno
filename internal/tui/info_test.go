package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/robertoplancarte/neptuno/internal/mcp"
	"github.com/robertoplancarte/neptuno/internal/proxy"
)

func TestDetailsGroups(t *testing.T) {
	m := newTestDashboard()
	r := dashboardRows()[0]
	r.URLs = []proxy.Link{{URL: "http://api.localhost"}}
	r.DependsOn = []string{"postgres", "valkey"}
	r.Git.Dirty = true
	r.Processes[1].Status = "exited"
	want := `api  ● partial

↗ URL         http://api.localhost

▸ Processes   ● web
              ○ worker  exited

◆ Git         main ±
              abc1234  Add login
              Roberto, 2h ago

≡ Env         [local] · staging · production
→ Depends on  postgres, valkey
`
	if got := ansi.Strip(m.details(r, 80)); got != want {
		t.Errorf("details =\n%s\nwant\n%s", got, want)
	}

	// A service has no empty groups, and shows its health with its state.
	if got := ansi.Strip(m.details(dashboardRows()[2], 80)); got != "postgres  ● running · healthy\n" {
		t.Errorf("service details =\n%s", got)
	}
}

func TestDetailsWrapLongValues(t *testing.T) {
	m := newTestDashboard()
	r := dashboardRows()[0]
	r.Git.Subject = "Let customers pay with a card they saved earlier"
	got := ansi.Strip(m.details(r, 47))
	if !strings.Contains(got, "              abc1234  Let customers pay with a\n              card they saved earlier\n") {
		t.Errorf("long subject not wrapped under itself:\n%s", got)
	}
}

// A panel too short for the details drops their blank lines before it cuts
// anything.
func TestDetailsCompactWhenShort(t *testing.T) {
	m := newTestDashboard()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	full := m.rightLines(30, 80)
	if !strings.HasPrefix(ansi.Strip(full[0]), " api  ● running") || full[1] != " " {
		t.Errorf("details have no margin or gap: %q", full[:2])
	}
	short := m.rightLines(len(full)-1, 80)
	for _, l := range short {
		if strings.TrimSpace(l) == "" {
			t.Errorf("blank line in a short panel: %q", short)
		}
	}
	if last := ansi.Strip(short[len(short)-1]); !strings.Contains(last, "[local]") {
		t.Errorf("last line = %q, want the env", last)
	}
}

func TestServerLabel(t *testing.T) {
	r := dashboardRows()[0]
	for h, want := range map[mcp.Health]string{mcp.Up: "● api-x", mcp.Down: "● api-x  not answering", mcp.NotFound: "● api-x  nothing at this path"} {
		r.MCPHealth = map[string]mcp.Health{"api-x": h}
		if got := ansi.Strip(serverLabel(r, "api-x")); got != want {
			t.Errorf("serverLabel(%s) = %q, want %q", h, got, want)
		}
	}
	r.MCPHealth = nil
	if got := ansi.Strip(serverLabel(r, "api-x")); got != "○ api-x  checking" {
		t.Errorf("unchecked server = %q", got)
	}
	r.Container, r.Supervised = "", false
	if got := ansi.Strip(serverLabel(r, "api-x")); got != "○ api-x  stopped" {
		t.Errorf("stopped repo's server = %q", got)
	}
}
