package orchestrate

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/state"
	"github.com/robertoplancarte/neptuno/internal/ticket"
)

// gitRunner runs git for real and fakes everything else.
type gitRunner struct{ *fakeRunner }

func (r gitRunner) Output(dir, name string, args ...string) (string, error) {
	if name == "git" {
		return ExecRunner{Out: io.Discard, Err: io.Discard}.Output(dir, name, args...)
	}
	return r.fakeRunner.Output(dir, name, args...)
}

// ticketSetup is setup with api and web as git repos on main, whose
// entrypoint.sh can reset the database.
func ticketSetup(t *testing.T) (*Orchestrator, *fakeRunner, func(repo string, args ...string) string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("TMUX", "")
	o, f := setup(t)
	o.Runner = gitRunner{f}
	root := o.Project.Root
	git := func(repo string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Dir = filepath.Join(root, "repos", repo)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, repo, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write(t, filepath.Join(root, "procfiles/web/Procfile"), "web: npm run dev\n")
	for _, repo := range []string{"api", "web"} {
		git(repo, "init", "--quiet", "--initial-branch=main")
		git(repo, "add", ".")
		git(repo, "commit", "--quiet", "-m", "first")
		write(t, filepath.Join(root, "dockerfiles", repo, "entrypoint.sh"), "[ $NEPTUNO_RESET_DB ]\n")
	}
	return o, f, git
}

func newTicket(t *testing.T, o *Orchestrator, name string, repos ...string) {
	t.Helper()
	if err := o.NewTicket(ticket.Ticket{Name: name, Branch: name, Change: repos}, ""); err != nil {
		t.Fatal(err)
	}
}

func switchTo(t *testing.T, o *Orchestrator, name string) TicketPlan {
	t.Helper()
	plan, err := o.PlanTicket(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := o.SwitchTicket(plan); err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestTickets(t *testing.T) {
	o, f, git := ticketSetup(t)
	root := o.Project.Root
	on := func(repo, want string) {
		t.Helper()
		if got := git(repo, "rev-parse", "--abbrev-ref", "HEAD"); got != want {
			t.Errorf("%s is on %s, want %s", repo, got, want)
		}
	}
	apiEnv := func() string { return read(t, filepath.Join(root, ".neptuno/env/api.env")) }
	webEnv := func() string { return read(t, filepath.Join(root, ".neptuno/env/web.env")) }

	newTicket(t, o, "A", "web", "api")
	newTicket(t, o, "B", "api")
	on("api", "main")

	// The ticket's values beat personal ones.
	write(t, filepath.Join(root, "environments/api/me.local.env"), "PORT=1\n")
	write(t, filepath.Join(root, "tickets/A/api.env"), "PORT=2\nNEPTUNO_RESET_DB=1\n")
	plan := switchTo(t, o, "A")
	on("api", "A")
	on("web", "A")
	if got := plan.Resets(); !reflect.DeepEqual(got, []string{"api", "web"}) {
		t.Errorf("resets %v, want api and web", got)
	}
	if env := apiEnv(); !strings.Contains(env, "PORT=2\n") || !strings.Contains(env, "NEPTUNO_RESET_DB=1\n") {
		t.Errorf("api's env lacks the ticket's values:\n%s", env)
	}

	// Switching to B stops what runs, sends web back to main and gives it a
	// fresh database once.
	f.cmds = nil
	plan = switchTo(t, o, "B")
	on("api", "B")
	on("web", "main")
	if got := plan.Resets(); !reflect.DeepEqual(got, []string{"api", "web"}) {
		t.Errorf("resets %v, want api and web", got)
	}
	if !slices.Contains(f.cmds, "docker compose stop api web") {
		t.Errorf("the running repos were not stopped: %q", f.cmds)
	}
	if !strings.Contains(webEnv(), "NEPTUNO_RESET_DB=1\n") {
		t.Errorf("web keeps the ticket's migrations:\n%s", webEnv())
	}
	if strings.Contains(apiEnv(), "PORT=2\n") {
		t.Errorf("api still has A's env:\n%s", apiEnv())
	}
	if err := o.WriteEnvFiles(loadState(t, root), nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(webEnv(), "NEPTUNO_RESET_DB") {
		t.Error("web's reset outlives the switch")
	}

	// Leaving returns api to main, not to A.
	switchTo(t, o, "")
	on("api", "main")
	if st := loadState(t, root); st.Ticket != nil {
		t.Errorf("still on %+v", st.Ticket)
	}
	if names, _ := ticket.List(root); !reflect.DeepEqual(names, []string{"A", "B"}) {
		t.Errorf("tickets = %v", names)
	}
}

func loadState(t *testing.T, root string) state.State {
	t.Helper()
	st, err := state.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestTicketRefusesUncommittedChanges(t *testing.T) {
	o, _, git := ticketSetup(t)
	newTicket(t, o, "A", "api", "web")
	write(t, o.Project.Path("repos/web/README"), "changed")
	if _, err := o.PlanTicket("A"); err == nil || !strings.Contains(err.Error(), "uncommitted changes in web") {
		t.Errorf("err = %v, want web's uncommitted changes", err)
	}
	if got := git("api", "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Errorf("api moved to %s", got)
	}
}

func TestTicketPutsReposBackWhenACheckoutFails(t *testing.T) {
	o, _, git := ticketSetup(t)
	newTicket(t, o, "A", "api", "web")
	// The branch has a file that is untracked on main, so git refuses.
	git("web", "switch", "--quiet", "A")
	write(t, o.Project.Path("repos/web/new"), "theirs")
	git("web", "add", ".")
	git("web", "commit", "--quiet", "-m", "new")
	git("web", "switch", "--quiet", "main")
	write(t, o.Project.Path("repos/web/new"), "mine")

	plan, err := o.PlanTicket("A")
	if err != nil {
		t.Fatal(err)
	}
	if err := o.SwitchTicket(plan); err == nil || !strings.Contains(err.Error(), "not switched") {
		t.Errorf("err = %v, want a failed switch", err)
	}
	if got := git("api", "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Errorf("api was left on %s", got)
	}
	if st := loadState(t, o.Project.Root); st.Ticket != nil {
		t.Error("the ticket is active after a failed switch")
	}
}

func TestTicketKeepsDataWhenToldTo(t *testing.T) {
	o, _, git := ticketSetup(t)
	newTicket(t, o, "A", "api", "web")
	write(t, o.Project.Path("tickets/A/api.env"), "")
	if err := os.Remove(o.Project.Path("dockerfiles/web/entrypoint.sh")); err != nil {
		t.Fatal(err)
	}
	plan := switchTo(t, o, "A")
	if got := plan.Resets(); got != nil {
		t.Errorf("resets %v, want none", got)
	}
	if note := plan.Moves[1].Note; !strings.Contains(note, "isn't reset") {
		t.Errorf("web's note = %q, want that its database isn't reset", note)
	}

	// A repo moved by hand stays where it is on the way out.
	git("web", "switch", "--quiet", "-c", "other")
	switchTo(t, o, "")
	if got := git("web", "rev-parse", "--abbrev-ref", "HEAD"); got != "other" {
		t.Errorf("web moved to %s", got)
	}
}

func TestTicketReturnsToADetachedCommitAndUsesOriginsBranch(t *testing.T) {
	o, _, git := ticketSetup(t)
	upstream := t.TempDir()
	git("api", "clone", "--quiet", "--bare", ".", upstream)
	git("api", "remote", "add", "origin", upstream)
	git("api", "push", "--quiet", "origin", "main:A")
	sha := git("api", "rev-parse", "HEAD")
	git("api", "switch", "--quiet", "--detach")

	newTicket(t, o, "A", "api")
	if got := git("api", "rev-parse", "--abbrev-ref", "A@{upstream}"); got != "origin/A" {
		t.Errorf("A tracks %q, want origin/A", got)
	}
	switchTo(t, o, "A")
	switchTo(t, o, "")
	if got := git("api", "rev-parse", "--abbrev-ref", "HEAD"); got != "HEAD" {
		t.Errorf("api is on %s, want a detached HEAD", got)
	}
	if got := git("api", "rev-parse", "HEAD"); got != sha {
		t.Errorf("api is at %s, want %s", got, sha)
	}
}

func TestDeleteTicketBranchesKeepsUnmerged(t *testing.T) {
	o, _, git := ticketSetup(t)
	newTicket(t, o, "A", "api", "web")
	git("web", "switch", "--quiet", "A")
	git("web", "commit", "--quiet", "--allow-empty", "-m", "work")
	git("web", "switch", "--quiet", "main")
	o.DeleteTicketBranches(ticket.Ticket{Name: "A", Branch: "A", Change: []string{"api", "web"}})
	if git("api", "branch", "--list", "A") != "" {
		t.Error("api's merged branch is still there")
	}
	if git("web", "branch", "--list", "A") == "" {
		t.Error("web's unmerged branch was deleted")
	}
}

func TestNewTicketRejects(t *testing.T) {
	o, _, _ := ticketSetup(t)
	for _, tk := range []ticket.Ticket{
		{Name: "../x", Branch: "x", Change: []string{"api"}},
		{Name: "x", Branch: "a..b", Change: []string{"api"}},
		{Name: "x", Branch: "x", Change: []string{"nope"}},
		{Name: "x", Branch: "x", Change: []string{"docs"}}, // no .git
	} {
		if err := o.NewTicket(tk, ""); err == nil {
			t.Errorf("%+v was accepted", tk)
		}
	}
}

func TestRestartWithFreshDB(t *testing.T) {
	o, f, _ := ticketSetup(t)
	if err := o.RestartWithFreshDB("api", RestartOptions{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"docker compose stop api", "docker compose up --detach postgres api"}; !reflect.DeepEqual(f.cmds[:2], want) {
		t.Errorf("commands = %q, want %q first", f.cmds, want)
	}
	if env := read(t, o.Project.Path(".neptuno/env/api.env")); !strings.Contains(env, "NEPTUNO_RESET_DB=1\n") {
		t.Errorf("api's env has no reset:\n%s", env)
	}
	if env := read(t, o.Project.Path(".neptuno/env/web.env")); strings.Contains(env, "NEPTUNO_RESET_DB") {
		t.Errorf("web is reset too:\n%s", env)
	}
	if err := o.RestartWithFreshDB("docs", RestartOptions{}); err == nil {
		t.Error("docs has no entrypoint.sh but was accepted")
	}
}

func TestTicketRunsAndLeavesOut(t *testing.T) {
	o, f, _ := ticketSetup(t)
	root := o.Project.Root
	tk := ticket.Ticket{Name: "A", Branch: "A", Change: []string{"web"}, Without: []string{"valkey"}}
	tk.SetRun([]string{"docs"}, nil)
	if err := o.NewTicket(tk, ""); err != nil {
		t.Fatal(err)
	}
	loaded, err := ticket.Load(root, "A")
	if err != nil || !reflect.DeepEqual(loaded.Runs(), []string{"docs", "web"}) || !reflect.DeepEqual(loaded.Extra(), []string{"docs"}) {
		t.Fatalf("loaded %+v, %v", loaded, err)
	}
	switchTo(t, o, "A")
	if !slices.Contains(f.cmds, "docker compose up --detach --no-deps postgres api web") {
		t.Errorf("valkey was not left out: %q", f.cmds)
	}
	if _, ok := fakeSup(o).Processes("docs"); !ok {
		t.Error("docs, which the ticket runs, was not started")
	}
	// A later up leaves it out too, unless it is named.
	if plan, err := o.Plan(UpOptions{Selected: []string{"web"}}); err != nil || slices.Contains(plan.Services, "valkey") {
		t.Errorf("plan = %+v, %v, want no valkey", plan, err)
	}
	if plan, err := o.Plan(UpOptions{Selected: []string{"web", "valkey"}}); err != nil || !slices.Contains(plan.Services, "valkey") {
		t.Errorf("plan = %+v, %v, want valkey", plan, err)
	}

	// Dropping web removes its untouched env file, so it isn't reset for
	// good, and web leaves the ticket on the next switch.
	loaded.Change = []string{"api"}
	loaded.SetRun(nil, []string{"api"})
	loaded.Without = nil
	if err := o.EditTicket(loaded); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "tickets/A/web.env")); err == nil {
		t.Error("web.env is still there")
	}
	again, err := ticket.Load(root, "A")
	if err != nil || len(again.Runs()) != 0 || !reflect.DeepEqual(again.BranchOnly(), []string{"api"}) {
		t.Errorf("reloaded %+v, %v, want api changed but not run", again, err)
	}
	for _, bad := range []ticket.Ticket{
		{Name: "A", Branch: "A", Change: []string{"api"}, Without: []string{"api"}},
		{Name: "A", Branch: "A", Change: []string{"api"}, Without: []string{"nope"}},
		{Name: "A", Branch: "A"},
	} {
		if err := o.EditTicket(bad); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}

func TestTicketStopsOthers(t *testing.T) {
	o, f, git := ticketSetup(t)
	newTicket(t, o, "A", "web")
	newTicket(t, o, "B", "api")
	switchTo(t, o, "A")
	fakeSup(o).running("docs", "docs")
	plan, err := o.PlanTicket("B")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.Others, []string{"docs", "web"}) {
		t.Fatalf("others = %v, want docs and web", plan.Others)
	}
	plan.StopOthers = true
	f.cmds = nil
	if err := o.SwitchTicket(plan); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"docs", "web"} {
		if _, ok := fakeSup(o).Processes(repo); ok {
			t.Errorf("%s still runs", repo)
		}
	}
	if got := git("web", "branch", "--show-current"); got != "main" {
		t.Errorf("web is on %s, want main", got)
	}
}

func TestTicketsAndTheirRepos(t *testing.T) {
	o, _, git := ticketSetup(t)
	newTicket(t, o, "A", "api", "web")
	upstream := t.TempDir()
	git("web", "clone", "--quiet", "--bare", ".", upstream)
	git("web", "remote", "add", "origin", upstream)
	git("web", "fetch", "--quiet", "origin")
	switchTo(t, o, "A")
	git("web", "commit", "--quiet", "--allow-empty", "-m", "work")
	write(t, o.Project.Path("repos/web/README"), "changed")

	list, err := o.Tickets()
	if err != nil || len(list) != 1 || !list[0].Active || list[0].Err != nil {
		t.Fatalf("tickets = %+v, %v", list, err)
	}
	want := []TicketRepo{
		{Repo: "api", On: "A", HasBranch: true, Unpushed: -1},
		{Repo: "web", On: "A", HasBranch: true, Dirty: true, Unpushed: 1},
	}
	if got := o.TicketRepos(list[0].Ticket); !reflect.DeepEqual(got, want) {
		t.Errorf("repos = %+v, want %+v", got, want)
	}
	// An active ticket whose folder is gone can still be left.
	if err := ticket.Remove(o.Project.Root, "A"); err != nil {
		t.Fatal(err)
	}
	if list, _ := o.Tickets(); len(list) != 1 || !list[0].Active || list[0].Err == nil {
		t.Errorf("tickets = %+v, want A with an error", list)
	}
}
