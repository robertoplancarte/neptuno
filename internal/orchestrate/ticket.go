package orchestrate

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/state"
	"github.com/robertoplancarte/neptuno/internal/ticket"
)

// TicketMove is what switching tickets does to one repo.
type TicketMove struct {
	Repo string
	// From is the branch the repo is on, or its commit when HEAD is
	// detached, and To the one it goes to. They are equal when it stays.
	From, To string
	// Leaving is true for a repo only the ticket being left changes.
	Leaving bool
	// Start is true when the repo runs after the switch.
	Start bool
	// ResetDB is true when the repo then starts from a fresh database.
	ResetDB bool
	// Note says what the user should know about the repo, if anything.
	Note string
}

// TicketPlan is a checked switch to a ticket, or away from any.
type TicketPlan struct {
	// Ticket is the one to switch to, nil to only leave the active one.
	Ticket *ticket.Ticket
	Moves  []TicketMove

	// Run is what the ticket runs, whether it changes it or not.
	Run []string
	// Others are repos that run and the ticket doesn't need. They are left
	// running unless StopOthers.
	Others     []string
	StopOthers bool

	stop []string
	next *state.ActiveTicket
}

// Resets lists the repos whose databases the switch resets.
func (p TicketPlan) Resets() []string {
	var out []string
	for _, m := range p.Moves {
		if m.ResetDB {
			out = append(out, m.Repo)
		}
	}
	return out
}

// repoGit runs git in a repo's checkout.
func (o *Orchestrator) repoGit(repo string, args ...string) (string, error) {
	return o.Runner.Output(o.Project.Path("repos", repo), "git", args...)
}

func (o *Orchestrator) hasRef(repo, ref string) bool {
	_, err := o.repoGit(repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	return err == nil
}

// checkTicketRepo reports why a ticket can't change repo.
func (o *Orchestrator) checkTicketRepo(repo string) error {
	if !o.Project.IsRepo(repo) {
		return fmt.Errorf("unknown repo %q", repo)
	}
	// Without its own .git, git would act on the project's checkout.
	if _, err := os.Stat(o.Project.Path("repos", repo, ".git")); err != nil {
		return fmt.Errorf("repos/%s is not a git checkout; a submodule needs `git submodule update --init`", repo)
	}
	if !o.hasRef(repo, "HEAD") {
		return fmt.Errorf("repos/%s has no commits to branch from yet", repo)
	}
	return nil
}

// head is the branch repo is on, or its commit when HEAD is detached.
func (o *Orchestrator) head(repo string) (string, error) {
	if branch, err := o.repoGit(repo, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil && branch != "" {
		return branch, nil
	}
	return o.repoGit(repo, "rev-parse", "HEAD")
}

// defaultBase is the ref new branches of repo start from: its remote's
// default branch, or else a local main or master. "" when it has neither.
func (o *Orchestrator) defaultBase(repo string) string {
	if ref, err := o.repoGit(repo, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil && ref != "" && o.hasRef(repo, "refs/remotes/"+ref) {
		return ref
	}
	for _, ref := range []string{"origin/main", "origin/master", "main", "master"} {
		full := "refs/heads/" + ref
		if strings.HasPrefix(ref, "origin/") {
			full = "refs/remotes/" + ref
		}
		if o.hasRef(repo, full) {
			return ref
		}
	}
	return ""
}

// ensureBranch creates branch in repo unless it has it: tracking origin's
// when origin has one, or else from base, or the default one when base is "".
func (o *Orchestrator) ensureBranch(repo, branch, base string) error {
	if o.hasRef(repo, "refs/heads/"+branch) {
		fmt.Fprintf(o.Log, "%s: branch %s exists already\n", repo, branch)
		return nil
	}
	if o.hasRef(repo, "refs/remotes/origin/"+branch) {
		fmt.Fprintf(o.Log, "%s: branch %s from origin\n", repo, branch)
		_, err := o.repoGit(repo, "branch", "--track", branch, "origin/"+branch)
		return err
	}
	if base == "" {
		if base = o.defaultBase(repo); base == "" {
			base = "HEAD"
		}
	}
	fmt.Fprintf(o.Log, "%s: new branch %s from %s\n", repo, branch, base)
	_, err := o.repoGit(repo, "branch", "--no-track", branch, base)
	return err
}

// checkTicket reports what is wrong with a ticket's lists.
func (o *Orchestrator) checkTicket(t ticket.Ticket) error {
	if len(t.Change) == 0 {
		return errors.New("a ticket changes at least one repo")
	}
	for _, repo := range t.Change {
		if err := o.checkTicketRepo(repo); err != nil {
			return err
		}
	}
	for _, name := range append(slices.Clone(t.Runs()), t.Without...) {
		if _, ok := o.Project.Services[name]; !ok && !o.Project.IsRepo(name) {
			return fmt.Errorf("unknown repo or service %q", name)
		}
	}
	for _, name := range t.Without {
		if slices.Contains(t.Runs(), name) {
			return fmt.Errorf("%s is both run and left out", name)
		}
	}
	return nil
}

// EditTicket saves a ticket whose lists changed. SwitchTicket to it applies
// them.
func (o *Orchestrator) EditTicket(t ticket.Ticket) error {
	slices.Sort(t.Change)
	t.Change = slices.Compact(t.Change)
	if err := o.checkTicket(t); err != nil {
		return err
	}
	return ticket.Save(o.Project.Root, t)
}

// ActiveTicket is the active ticket, or nil without one, or when its folder
// is gone.
func (o *Orchestrator) ActiveTicket() (*ticket.Ticket, error) {
	st, err := state.Load(o.Project.Root)
	if err != nil || st.Ticket == nil || !ticket.Exists(o.Project.Root, st.Ticket.Name) {
		return nil, err
	}
	t, err := ticket.Load(o.Project.Root, st.Ticket.Name)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ticketWithout is opts.Without plus the dependencies the active ticket
// leaves out, of those in every, which the selection depends on.
func (o *Orchestrator) ticketWithout(opts UpOptions, every []string) ([]string, error) {
	t, err := o.ActiveTicket()
	if err != nil || t == nil {
		return opts.Without, err
	}
	out := slices.Clone(opts.Without)
	for _, name := range t.Without {
		_, known := o.Project.Services[name]
		needed := slices.Contains(every, name) || name == proxyService && known
		if needed && !slices.Contains(opts.Selected, name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out, nil
}

// TicketInfo is a ticket in a list of them.
type TicketInfo struct {
	ticket.Ticket
	Active bool
	// Err says why its ticket.yml can't be used.
	Err error
}

// Tickets lists the project's tickets by name. The active one is listed even
// when its files are gone, so it can be closed.
func (o *Orchestrator) Tickets() ([]TicketInfo, error) {
	root := o.Project.Root
	names, err := ticket.List(root)
	if err != nil {
		return nil, err
	}
	st, err := state.Load(root)
	if err != nil {
		return nil, err
	}
	var list []TicketInfo
	seen := false
	for _, name := range names {
		t, err := ticket.Load(root, name)
		active := st.Ticket != nil && st.Ticket.Name == name
		seen = seen || active
		list = append(list, TicketInfo{Ticket: t, Active: active, Err: err})
	}
	if st.Ticket != nil && !seen {
		t := ticket.Ticket{Name: st.Ticket.Name, Branch: st.Ticket.Branch, Change: slices.Sorted(maps.Keys(st.Ticket.Return))}
		list = append(list, TicketInfo{Ticket: t, Active: true, Err: fmt.Errorf("%s/%s is gone; close the ticket to go back", ticket.Dir, t.Name)})
	}
	return list, nil
}

// TicketRepo is how far a ticket is in one of the repos it changes.
type TicketRepo struct {
	Repo string
	// On is the branch the repo is on now, or its commit.
	On string
	// HasBranch is false until the ticket's branch exists there.
	HasBranch bool
	// Dirty is true when the repo has uncommitted changes.
	Dirty bool
	// Unpushed counts the branch's commits no remote has, or is -1 when the
	// repo has no remote.
	Unpushed int
	// Err says why its state is unknown.
	Err error
}

// TicketRepos looks at the repos a ticket changes.
func (o *Orchestrator) TicketRepos(t ticket.Ticket) []TicketRepo {
	var list []TicketRepo
	for _, repo := range t.Change {
		r := TicketRepo{Repo: repo, Unpushed: -1}
		if r.Err = o.checkTicketRepo(repo); r.Err == nil {
			r.On, r.Err = o.head(repo)
			r.HasBranch = o.hasRef(repo, "refs/heads/"+t.Branch)
			changes, _ := o.repoGit(repo, "status", "--porcelain", "--untracked-files=no")
			r.Dirty = changes != ""
			if remotes, _ := o.repoGit(repo, "remote"); remotes != "" && r.HasBranch {
				if n, err := o.repoGit(repo, "rev-list", "--count", "refs/heads/"+t.Branch, "--not", "--remotes"); err == nil {
					r.Unpushed, _ = strconv.Atoi(n)
				}
			}
		}
		list = append(list, r)
	}
	return list
}

// NewTicket creates a ticket and its branch in every repo it changes,
// without checking them out. from is what the new branches start at, each
// repo's default branch when empty.
func (o *Orchestrator) NewTicket(t ticket.Ticket, from string) error {
	root := o.Project.Root
	if err := ticket.CheckName(t.Name); err != nil {
		return err
	}
	if ticket.Exists(root, t.Name) {
		return fmt.Errorf("ticket %s exists already; switch to it with `neptuno ticket use %s`", t.Name, t.Name)
	}
	if _, err := o.Runner.Output(root, "git", "check-ref-format", "--branch", t.Branch); err != nil {
		return fmt.Errorf("%q is not a valid branch name", t.Branch)
	}
	slices.Sort(t.Change)
	t.Change = slices.Compact(t.Change)

	if err := o.checkTicket(t); err != nil {
		return err
	}
	bases := map[string]string{}
	for _, repo := range t.Change {
		if url, err := o.repoGit(repo, "remote", "get-url", "origin"); err == nil && url != "" {
			if _, err := o.repoGit(repo, "fetch", "--quiet", "origin"); err != nil {
				fmt.Fprintf(o.Log, "warning: could not fetch %s, so its branch may start from an old commit: %v\n", repo, err)
			}
		}
		if from == "" {
			continue
		}
		switch {
		case o.hasRef(repo, "refs/remotes/origin/"+from):
			bases[repo] = "origin/" + from
		case o.hasRef(repo, from):
			bases[repo] = from
		default:
			return fmt.Errorf("%s has no %s to start from", repo, from)
		}
	}
	for _, repo := range t.Change {
		if err := o.ensureBranch(repo, t.Branch, bases[repo]); err != nil {
			return fmt.Errorf("%s: %w", repo, err)
		}
	}
	return ticket.Save(root, t)
}

// PlanTicket checks a switch to the ticket called name, or away from the
// active one when name is "", without changing any repo.
func (o *Orchestrator) PlanTicket(name string) (TicketPlan, error) {
	p := o.Project
	var plan TicketPlan
	st, err := state.Load(p.Root)
	if err != nil {
		return plan, err
	}
	var enter []string
	next := st
	next.Ticket = nil
	if name != "" {
		t, err := ticket.Load(p.Root, name)
		if err != nil {
			return plan, err
		}
		if err := o.checkTicket(t); err != nil {
			return plan, err
		}
		if err := ticket.WriteEnvs(p.Root, t); err != nil {
			return plan, err
		}
		plan.Ticket, enter = &t, t.Change
		plan.next = &state.ActiveTicket{Name: t.Name, Branch: t.Branch, Return: map[string]string{}}
		next.Ticket = plan.next
	}
	var leave []string
	if st.Ticket != nil {
		for _, repo := range slices.Sorted(maps.Keys(st.Ticket.Return)) {
			if !slices.Contains(enter, repo) && p.IsRepo(repo) {
				leave = append(leave, repo)
			}
		}
	}

	// Compose refuses to load a project whose env files are missing, as
	// in a fresh clone.
	if err := o.WriteEnvFiles(st, nil); err != nil {
		return plan, err
	}
	if err := o.checkTools(true, true); err != nil {
		return plan, err
	}
	out, err := o.Runner.Output(p.Root, "docker", "compose", "ps", "--services", "--status", "running")
	if err != nil {
		return plan, fmt.Errorf("can't tell which containers run: %w", err)
	}
	up := strings.Fields(out)
	running := func(repo string) bool {
		_, supervised := o.supervisor().Processes(repo)
		return supervised || slices.Contains(up, repo)
	}
	startable, services := p.Selectable()
	if plan.Ticket != nil {
		for _, name := range plan.Ticket.Runs() {
			if slices.Contains(startable, name) || slices.Contains(services, name) {
				plan.Run = append(plan.Run, name)
			}
		}
		needed, err := p.ClosureWith(plan.Run, project.ClosureOptions{
			Env:     func(repo string) string { return next.EnvFor(repo, p.Config.DefaultEnv) },
			Without: plan.Ticket.Without,
		})
		if err != nil {
			return plan, err
		}
		for _, repo := range p.Repos {
			if running(repo) && !slices.Contains(needed, repo) && !slices.Contains(enter, repo) {
				plan.Others = append(plan.Others, repo)
			}
		}
	}

	for _, repo := range enter {
		m := TicketMove{Repo: repo, To: plan.Ticket.Branch, Start: slices.Contains(plan.Run, repo)}
		if m.From, err = o.head(repo); err != nil {
			return plan, fmt.Errorf("%s: %w", repo, err)
		}
		if back, ok := o.returnTo(st, repo); ok {
			plan.next.Return[repo] = back
		} else if m.From != m.To {
			plan.next.Return[repo] = m.From
		} else {
			plan.next.Return[repo] = strings.TrimPrefix(o.defaultBase(repo), "origin/")
		}
		wants, err := o.wantsFreshDB(next, repo)
		if err != nil {
			return plan, err
		}
		switch why := o.noFreshDB(repo); {
		case !m.Start && slices.Contains(startable, repo):
			m.Note = "the ticket doesn't run it"
		case !m.Start:
			m.Note = "compose.yml has no service for it, so it isn't started"
		case wants && why != "":
			m.Note = "its database, if it has one, isn't reset: " + why
		default:
			m.ResetDB = wants
		}
		plan.Moves = append(plan.Moves, m)
	}
	for _, repo := range leave {
		m := TicketMove{Repo: repo, Leaving: true}
		if err := o.checkTicketRepo(repo); err != nil {
			return plan, err
		}
		if m.From, err = o.head(repo); err != nil {
			return plan, fmt.Errorf("%s: %w", repo, err)
		}
		m.To = st.Ticket.Return[repo]
		switch {
		case m.From != st.Ticket.Branch:
			m.To, m.Note = m.From, "it isn't on "+st.Ticket.Branch+", so it stays as it is"
		case m.To == "" || m.To == m.From:
			m.To, m.Note = m.From, "neptuno doesn't know its default branch, so it stays on this one"
		case !o.hasRef(repo, "refs/heads/"+m.To) && !o.hasRef(repo, "refs/remotes/origin/"+m.To) && !o.hasRef(repo, m.To):
			return plan, fmt.Errorf("%s was at %s before the ticket, which is gone; check out another branch in repos/%s and try again", repo, m.To, repo)
		default:
			// Its database has the ticket's migrations, unless its
			// ticket env was told to keep the data.
			wants, err := o.wantsFreshDB(st, repo)
			if err != nil {
				return plan, err
			}
			m.Start = (running(repo) || slices.Contains(plan.Run, repo)) && slices.Contains(startable, repo)
			if wants && o.noFreshDB(repo) == "" {
				if m.Start {
					m.ResetDB = true
				} else {
					m.Note = "it isn't running, so its database keeps the ticket's migrations; `neptuno restart " + repo + " --reset-db` starts it with a fresh one"
				}
			}
		}
		plan.Moves = append(plan.Moves, m)
	}

	var dirty []string
	for _, m := range plan.Moves {
		if running(m.Repo) && (m.Start || !m.Leaving) {
			plan.stop = append(plan.stop, m.Repo)
		}
		if m.From == m.To {
			continue
		}
		changes, err := o.repoGit(m.Repo, "status", "--porcelain", "--untracked-files=no")
		if err != nil {
			return plan, fmt.Errorf("%s: %w", m.Repo, err)
		}
		if changes != "" {
			dirty = append(dirty, m.Repo)
		}
	}
	if len(dirty) > 0 {
		return plan, fmt.Errorf("uncommitted changes in %s; commit or stash them first. Nothing was switched", strings.Join(dirty, ", "))
	}
	return plan, nil
}

// returnTo is where repo was before the active ticket moved it.
func (o *Orchestrator) returnTo(st state.State, repo string) (string, bool) {
	if st.Ticket == nil {
		return "", false
	}
	back, ok := st.Ticket.Return[repo]
	return back, ok
}

// wantsFreshDB reports whether repo's env asks for a fresh database.
func (o *Orchestrator) wantsFreshDB(st state.State, repo string) (bool, error) {
	vars, err := ticket.Resolver(o.Project, st).Resolve(repo, st.EnvFor(repo, o.Project.Config.DefaultEnv), nil)
	if err != nil {
		return false, err
	}
	for _, v := range vars {
		if v.Key == ticket.ResetEnv {
			// As entrypoint.sh reads it.
			return v.Value == "1" || v.Value == "true" || v.Value == "yes", nil
		}
	}
	return false, nil
}

// noFreshDB says why repo can't start from a fresh database, or "" when its
// entrypoint.sh can do it.
func (o *Orchestrator) noFreshDB(repo string) string {
	if o.Project.RunMode(repo) == project.RunHost {
		return "it runs on the host, without an entrypoint.sh"
	}
	path := filepath.Join("dockerfiles", repo, "entrypoint.sh")
	b, err := os.ReadFile(o.Project.Path(path))
	if err != nil {
		return "it has no " + path
	}
	if !strings.Contains(string(b), ticket.ResetEnv) {
		return path + " doesn't handle " + ticket.ResetEnv
	}
	return ""
}

// SwitchTicket carries out a plan: it stops the repos, checks out their
// branches, makes the ticket the active one and starts the repos again. When
// a checkout fails, it puts back the ones already done.
func (o *Orchestrator) SwitchTicket(plan TicketPlan) error {
	p := o.Project
	if plan.StopOthers {
		plan.Moves = slices.Clone(plan.Moves)
		for i, m := range plan.Moves {
			if m.Leaving && m.Start && slices.Contains(plan.Others, m.Repo) {
				if m.ResetDB {
					fmt.Fprintf(o.Log, "%s's database keeps the last ticket's migrations; `neptuno restart %s --reset-db` starts it with a fresh one\n", m.Repo, m.Repo)
				}
				plan.Moves[i].Start, plan.Moves[i].ResetDB = false, false
			}
		}
		for _, repo := range plan.Others {
			if !slices.Contains(plan.stop, repo) {
				plan.stop = append(plan.stop, repo)
			}
		}
	}
	// Make missing branches first, while a failure has touched nothing.
	if plan.Ticket != nil {
		for _, m := range plan.Moves {
			if !m.Leaving && !o.hasRef(m.Repo, "refs/heads/"+m.To) {
				if err := o.ensureBranch(m.Repo, m.To, ""); err != nil {
					return fmt.Errorf("%s: %w", m.Repo, err)
				}
			}
		}
	}
	if len(plan.stop) > 0 {
		if err := o.Down(plan.stop); err != nil {
			return err
		}
	}
	for i, m := range plan.Moves {
		if m.From == m.To {
			continue
		}
		fmt.Fprintf(o.Log, "%s: %s → %s\n", m.Repo, m.From, m.To)
		err := o.checkout(m.Repo, m.To)
		if err == nil {
			continue
		}
		err = fmt.Errorf("%s: %w", m.Repo, err)
		for _, done := range plan.Moves[:i] {
			if done.From == done.To {
				continue
			}
			if back := o.checkout(done.Repo, done.From); back != nil {
				err = errors.Join(err, fmt.Errorf("could not put %s back on %s: %w", done.Repo, done.From, back))
			}
		}
		hint := ""
		if len(plan.stop) > 0 {
			hint = "; start the repos again with `neptuno up -d " + strings.Join(plan.stop, " ") + "`"
		}
		return fmt.Errorf("the ticket was not switched%s: %w", hint, err)
	}

	st, err := state.Load(p.Root)
	if err != nil {
		return err
	}
	st.Ticket = plan.next
	if err := state.Save(p.Root, st); err != nil {
		return err
	}
	if err := o.WriteEnvFiles(st, nil); err != nil {
		return err
	}

	start, reset := slices.Clone(plan.Run), []string(nil)
	for _, m := range plan.Moves {
		if m.Start && !slices.Contains(start, m.Repo) {
			start = append(start, m.Repo)
		}
		// A repo that leaves lost the ticket's env, which asked for it.
		if m.Leaving && m.ResetDB {
			reset = append(reset, m.Repo)
		}
	}
	if len(start) == 0 {
		return nil
	}
	if err := o.Up(UpOptions{Selected: start, ResetDB: reset, Detach: true}); err != nil {
		return fmt.Errorf("the branches are switched, but the repos did not start; fix this and run `neptuno up -d %s`: %w", strings.Join(start, " "), err)
	}
	return nil
}

// checkout switches repo to a branch, or to a commit with a detached HEAD.
func (o *Orchestrator) checkout(repo, target string) error {
	args := []string{"switch", "--quiet", target}
	if !o.hasRef(repo, "refs/heads/"+target) {
		if o.hasRef(repo, "refs/remotes/origin/"+target) {
			args = []string{"switch", "--quiet", "--track", "origin/" + target}
		} else {
			args = []string{"switch", "--quiet", "--detach", target}
		}
	}
	_, err := o.repoGit(repo, args...)
	return err
}

// DeleteTicketBranches deletes the ticket's branches git knows to be merged,
// and says which it keeps.
func (o *Orchestrator) DeleteTicketBranches(t ticket.Ticket) {
	for _, repo := range t.Change {
		if o.checkTicketRepo(repo) != nil || !o.hasRef(repo, "refs/heads/"+t.Branch) {
			continue
		}
		// Merged into the default branch, not only pushed, which is all
		// that `git branch -d` checks.
		base := o.defaultBase(repo)
		if base == t.Branch {
			continue
		}
		merged := false
		if base != "" {
			_, err := o.repoGit(repo, "merge-base", "--is-ancestor", "refs/heads/"+t.Branch, base)
			merged = err == nil
		}
		if !merged {
			fmt.Fprintf(o.Log, "%s: kept branch %s, which isn't merged; `git -C repos/%s branch -D %s` deletes it\n", repo, t.Branch, repo, t.Branch)
			continue
		}
		if _, err := o.repoGit(repo, "branch", "-D", t.Branch); err != nil {
			fmt.Fprintf(o.Log, "%s: kept branch %s: %v\n", repo, t.Branch, err)
			continue
		}
		fmt.Fprintf(o.Log, "%s: deleted branch %s\n", repo, t.Branch)
	}
}

// RestartWithFreshDB restarts a repo's container so that its entrypoint.sh
// drops the database, migrates and seeds it, then waits for the app.
func (o *Orchestrator) RestartWithFreshDB(repo string, opts RestartOptions) error {
	if !o.Project.IsRepo(repo) {
		return fmt.Errorf("unknown repo %q", repo)
	}
	if why := o.noFreshDB(repo); why != "" {
		return fmt.Errorf("can't reset %s's database: %s", repo, why)
	}
	st, err := state.Load(o.Project.Root)
	if err != nil {
		return err
	}
	// Stopping needs them: compose won't load the project without.
	if err := o.WriteEnvFiles(st, nil); err != nil {
		return err
	}
	if err := o.Down([]string{repo}); err != nil {
		return err
	}
	if err := o.Up(UpOptions{Selected: []string{repo}, ResetDB: []string{repo}, Detach: true}); err != nil {
		return err
	}
	if _, supervised := o.supervisor().Processes(repo); opts.Wait <= 0 || !supervised {
		return nil
	}
	return o.waitUp(repo, "", nil, opts.Wait)
}
