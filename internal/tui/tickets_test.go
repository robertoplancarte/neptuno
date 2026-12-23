package tui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/orchestrate"
	"github.com/robertoplancarte/neptuno/internal/ticket"
)

func newTicketsDashboard(t *testing.T) *dashboard {
	t.Helper()
	m := newTestDashboard()
	m.opts.Neptuno, m.opts.Root = "echo", t.TempDir()
	m.opts.Tickets = func() ([]orchestrate.TicketInfo, error) {
		return []orchestrate.TicketInfo{
			{Ticket: ticket.Ticket{Name: "ABC-1", Branch: "ABC-1", Change: []string{"api"}}, Active: true},
			{Ticket: ticket.Ticket{Name: "ABC-2", Branch: "feature/x", Change: []string{"api", "docs"}, Without: []string{"postgres"}}},
		}, nil
	}
	m.opts.TicketRepos = func(tk ticket.Ticket) []orchestrate.TicketRepo {
		return []orchestrate.TicketRepo{{Repo: "api", On: "ABC-1", HasBranch: true, Dirty: true, Unpushed: 2}}
	}
	m.opts.PlanTicket = func(name string) (orchestrate.TicketPlan, error) {
		return orchestrate.TicketPlan{
			Moves:  []orchestrate.TicketMove{{Repo: "api", From: "ABC-1", To: "feature/x", Start: true, ResetDB: true}},
			Run:    []string{"api", "docs"},
			Others: []string{"shop"},
		}, nil
	}
	m.width, m.height = 140, 40
	m.Update(m.loadTickets()())
	return m
}

func TestDashboardMovesThroughTickets(t *testing.T) {
	m := newTicketsDashboard(t)
	if view := m.View(); !strings.Contains(view, "Tickets 2") || !strings.Contains(view, "feature/x") && !strings.Contains(view, "ABC-2") {
		t.Fatalf("no Tickets list:\n%s", view)
	}
	// Up from the first repo reaches the last ticket, then the first, then
	// the Project box; down goes back the same way.
	on := func(want string) {
		t.Helper()
		if tk, _ := m.currentTicket(); tk.Name != want {
			t.Errorf("on ticket %q, want %q", tk.Name, want)
		}
	}
	key(m, "k")
	on("ABC-2")
	key(m, "k")
	on("ABC-1")
	key(m, "k")
	if !m.onProject || m.onTicket {
		t.Error("up from the first ticket did not reach the Project box")
	}
	key(m, "j")
	on("ABC-1")
	key(m, "j", "j")
	if r, ok := m.current(); !ok || r.Name != "api" {
		t.Errorf("down from the last ticket: on %q, want api", r.Name)
	}
	// Lists cycle through it too, to the ticket last visited, and a click
	// selects a ticket.
	key(m, "h")
	on("ABC-2")
	key(m, "l")
	if m.onTicket {
		t.Error("right from the tickets stayed there")
	}
	click(t, m, "ABC-1")
	on("ABC-1")
	// Its name is in the ticket's panel too, so click the list's title.
	click(t, m, "Services 1")
	if r, ok := m.current(); !ok || r.Name != "postgres" {
		t.Errorf("click on postgres: on %q", r.Name)
	}
}

func TestDashboardSwitchesTicketAfterAsking(t *testing.T) {
	m := newTicketsDashboard(t)
	key(m, "k")
	m.Update(m.fetchPanel()())
	if view := m.View(); !strings.Contains(view, "± uncommitted changes · 2 commits to push") || !strings.Contains(view, "Leaves out postgres") {
		t.Errorf("ticket panel:\n%s", view)
	}
	ask := func() {
		t.Helper()
		m.actions = map[string]*action{}
		m.selectTickets()
		plan := m.askTicket(m.tickets[1], false)
		m.Update(plan())
	}
	ask()
	view := m.View()
	for _, want := range []string{"Switch to ABC-2?", "ABC-1 → feature/x", "also starts docs", "databases of api will be lost", "stop shop"} {
		if !strings.Contains(view, want) {
			t.Errorf("question missing %q:\n%s", want, view)
		}
	}
	if cmd := key(m, "n"); cmd != nil || m.ask != nil || len(m.actions) != 0 {
		t.Errorf("n went ahead: %v", m.actions)
	}
	for k, want := range map[string]string{"y": "ticket use --yes ABC-2", "o": "ticket use --yes --stop-others ABC-2"} {
		ask()
		cmd := key(m, k)
		a := m.actions[ticketAction("ABC-2")]
		if a == nil || m.actions["api"] != a {
			t.Fatalf("%s started nothing", k)
		}
		drain(t, m, cmd)
		if !reflect.DeepEqual(a.lines, []string{want}) {
			t.Errorf("%s ran %q, want %q", k, a.lines, want)
		}
	}
	// u works on the active ticket only.
	m.actions = map[string]*action{}
	m.ticketCursor = 1
	if key(m, "u"); len(m.actions) != 0 {
		t.Error("u started a ticket that isn't active")
	}
}

func TestTicketFormCreatesAndEdits(t *testing.T) {
	m := newTicketsDashboard(t)
	key(m, "t")
	if m.ticketForm == nil {
		t.Fatal("t opened no form")
	}
	key(m, "A", "B", "enter", "enter")
	// api: change and run; docs: run, unchanged; postgres: leave out.
	key(m, " ", "down", " ", " ", "down", " ", " ")
	want := []string{"ticket", "new", "AB", "api", "--run=docs", "--without=postgres"}
	if got := m.ticketForm.args(); !reflect.DeepEqual(got, want) {
		t.Errorf("args = %q, want %q", got, want)
	}
	if view := m.View(); !strings.Contains(view, "run, unchanged") || !strings.Contains(view, "Runs: neptuno ticket new AB") {
		t.Errorf("form:\n%s", view)
	}
	cmd := key(m, "down", "enter")
	drain(t, m, cmd)
	if m.ticketForm != nil || m.focusTicket != "AB" {
		t.Errorf("form still open, or the cursor isn't headed for AB: %q", m.focusTicket)
	}

	m.openTicketForm(&m.tickets[1])
	want = []string{"ticket", "edit", "ABC-2", "--change=api,docs", "--run=", "--branch-only=", "--without=postgres"}
	if got := m.ticketForm.args(); !reflect.DeepEqual(got, want) {
		t.Errorf("edit args = %q, want %q", got, want)
	}
	key(m, "esc")

	// A new ticket needs a name and a repo to change.
	key(m, "t")
	m.ticketForm.row = m.ticketForm.submitRow()
	if cmd := key(m, "enter"); cmd != nil || m.ticketForm.err == "" {
		t.Error("an empty form was sent")
	}
}

func TestEmptyTicketsList(t *testing.T) {
	m := newTicketsDashboard(t)
	m.Update(ticketsMsg{})
	key(m, "k")
	if !m.onTicket || !strings.Contains(m.View(), newTicketLine) {
		t.Errorf("up from the repos did not reach the empty list:\n%s", m.View())
	}
	key(m, "enter")
	if m.ticketForm == nil {
		t.Error("enter opened no form")
	}
}

func TestDashboardOpensPullRequestsAfterAsking(t *testing.T) {
	m := newTicketsDashboard(t)
	prs := []orchestrate.TicketPR{{Repo: "api", Slug: "acme/api", Commits: 1, Title: "ABC-2: Add cards"}, {Repo: "docs", Skip: "no commits yet"}}
	m.opts.PlanTicketPRs = func(string) (orchestrate.TicketPRPlan, error) { return orchestrate.TicketPRPlan{PRs: prs}, nil }
	for k, want := range map[string]string{"y": "ticket pr --yes ABC-2", "d": "ticket pr --yes --draft ABC-2", "x": ""} {
		m.actions = map[string]*action{}
		m.selectTickets()
		m.ticketCursor = 1
		m.Update(m.askPRs(m.tickets[1])())
		if view := m.View(); !strings.Contains(view, `open "ABC-2: Add cards" in acme/api (1 commit)`) || !strings.Contains(view, "docs: skipped, no commits yet") {
			t.Fatalf("question:\n%s", view)
		}
		cmd := key(m, k)
		a := m.actions[ticketAction("ABC-2")]
		if want == "" {
			if a != nil {
				t.Errorf("%s ran %+v", k, a)
			}
			continue
		}
		drain(t, m, cmd)
		if !reflect.DeepEqual(a.lines, []string{want}) {
			t.Errorf("%s ran %q, want %q", k, a.lines, want)
		}
	}
	// With nothing to open, no key opens anything.
	prs = prs[1:]
	m.actions = map[string]*action{}
	m.Update(m.askPRs(m.tickets[1])())
	if key(m, "y"); len(m.actions) != 0 || m.ask != nil {
		t.Errorf("y ran %v", m.actions)
	}
}
