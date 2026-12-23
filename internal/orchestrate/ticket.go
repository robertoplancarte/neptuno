package orchestrate

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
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

	bases := map[string]string{}
	for _, repo := range t.Change {
		if err := o.checkTicketRepo(repo); err != nil {
			return err
		}
	}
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
		for _, repo := range t.Change {
			if err := o.checkTicketRepo(repo); err != nil {
				return plan, err
			}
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
	startable, _ := p.Selectable()

	for _, repo := range enter {
		m := TicketMove{Repo: repo, To: plan.Ticket.Branch, Start: slices.Contains(startable, repo)}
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
			m.Start = running(repo) && slices.Contains(startable, repo)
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
		if m.Start && running(m.Repo) {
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

	var start, reset []string
	for _, m := range plan.Moves {
		if m.Start {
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
