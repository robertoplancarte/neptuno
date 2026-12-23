package orchestrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/robertoplancarte/neptuno/internal/ticket"
)

// The links between a ticket's pull requests sit between these in each
// one's description, so running it again replaces them.
const (
	prLinksStart = "<!-- neptuno:ticket -->"
	prLinksEnd   = "<!-- /neptuno:ticket -->"
)

// TicketPR is a ticket's pull request in one repo.
type TicketPR struct {
	Repo string
	// Slug is the repo's owner/name on GitHub.
	Slug string
	// Public is true when anyone can read the repo.
	Public bool
	// Commits counts the branch's commits that its base lacks.
	Commits int
	// Title is what a new pull request is called.
	Title string
	// Dirty is true when the repo has uncommitted changes, which the pull
	// request won't have.
	Dirty bool
	// Number, URL and Body are the open pull request's, once there is one.
	Number int
	URL    string
	Body   string
	// Skip says why there is nothing to push or open, or is "".
	Skip string
}

// TicketPRPlan is what OpenTicketPRs will do.
type TicketPRPlan struct {
	Ticket ticket.Ticket
	PRs    []TicketPR
	Opts   TicketPROptions
}

// TicketPROptions configures a ticket's pull requests.
type TicketPROptions struct {
	// Title replaces the title taken from each branch's first commit.
	Title string
	// Body starts each new pull request's description.
	Body string
	// Base is the branch they merge into, each repo's default when empty.
	Base  string
	Draft bool
	// NoLinks leaves out the links between them.
	NoLinks bool
}

// Active lists the pull requests to open or update.
func (p TicketPRPlan) Active() []TicketPR {
	return slices.DeleteFunc(slices.Clone(p.PRs), func(pr TicketPR) bool { return pr.Skip != "" })
}

// Exposes lists the private repos that links would name in a public repo's
// pull request.
func (p TicketPRPlan) Exposes() []string {
	var private []string
	public := false
	for _, pr := range p.Active() {
		if pr.Public {
			public = true
		} else {
			private = append(private, pr.Slug)
		}
	}
	if !public || p.Opts.NoLinks {
		return nil
	}
	return private
}

// Lines say what the plan does to each repo, for the user to confirm.
func (p TicketPRPlan) Lines() []string {
	var lines []string
	for _, pr := range p.PRs {
		commits := fmt.Sprintf("%d commits", pr.Commits)
		if pr.Commits == 1 {
			commits = "1 commit"
		}
		switch {
		case pr.Skip != "":
			lines = append(lines, fmt.Sprintf("  %s: skipped, %s", pr.Repo, pr.Skip))
			continue
		case pr.URL != "":
			lines = append(lines, fmt.Sprintf("  %s: push to %s (%s)", pr.Repo, pr.URL, commits))
		default:
			lines = append(lines, fmt.Sprintf("  %s: push and open \"%s\" in %s (%s)", pr.Repo, pr.Title, pr.Slug, commits))
		}
		if pr.Dirty {
			lines = append(lines, "    its uncommitted changes stay out")
		}
	}
	if private := p.Exposes(); len(private) > 0 {
		lines = append(lines, "note: the links name private repos in a public one's pull request: "+strings.Join(private, ", ")+" (--no-links leaves them out)")
	}
	return lines
}

// repoGH runs GitHub's CLI in a repo's checkout.
func (o *Orchestrator) repoGH(repo string, args ...string) (string, error) {
	return o.Runner.Output(o.Project.Path("repos", repo), "gh", args...)
}

// PlanTicketPRs checks what each of the ticket's repos has to push and
// whether its pull request is open already, without changing anything.
func (o *Orchestrator) PlanTicketPRs(name string, opts TicketPROptions) (TicketPRPlan, error) {
	plan := TicketPRPlan{Opts: opts}
	t, err := ticket.Load(o.Project.Root, name)
	if err != nil {
		return plan, err
	}
	plan.Ticket = t
	if o.Runner.LookPath("gh") != nil {
		return plan, errors.New("pull requests need GitHub's CLI: install it with `brew install gh`, or from https://cli.github.com, and run `gh auth login`")
	}
	for _, repo := range t.Change {
		pr, err := o.planTicketPR(t, repo, opts)
		if err != nil {
			return plan, fmt.Errorf("%s: %w", repo, err)
		}
		plan.PRs = append(plan.PRs, pr)
	}
	return plan, nil
}

func (o *Orchestrator) planTicketPR(t ticket.Ticket, repo string, opts TicketPROptions) (TicketPR, error) {
	pr := TicketPR{Repo: repo}
	if err := o.checkTicketRepo(repo); err != nil {
		return pr, err
	}
	branch := "refs/heads/" + t.Branch
	if !o.hasRef(repo, branch) {
		pr.Skip = "it has no " + t.Branch + " branch yet"
		return pr, nil
	}
	if url, err := o.repoGit(repo, "remote", "get-url", "origin"); err != nil || url == "" {
		pr.Skip = "it has no origin remote"
		return pr, nil
	}
	base := o.defaultBase(repo)
	if opts.Base != "" {
		base = "origin/" + opts.Base
		if !o.hasRef(repo, "refs/remotes/"+base) {
			return pr, fmt.Errorf("origin has no branch %s", opts.Base)
		}
	}
	if base == "" {
		return pr, errors.New("neptuno doesn't know its default branch; pass --base")
	}
	if strings.TrimPrefix(base, "origin/") == t.Branch {
		pr.Skip = t.Branch + " is the branch it would merge into"
		return pr, nil
	}
	log, err := o.repoGit(repo, "log", "--reverse", "--format=%s", base+".."+branch)
	if err != nil {
		return pr, err
	}
	if log != "" {
		subjects := strings.Split(log, "\n")
		pr.Commits, pr.Title = len(subjects), subjects[0]
	}
	if !strings.Contains(strings.ToLower(pr.Title), strings.ToLower(t.Name)) {
		pr.Title = t.Name + ": " + pr.Title
	}
	if opts.Title != "" {
		pr.Title = opts.Title
	}
	if on, _ := o.head(repo); on == t.Branch {
		changes, _ := o.repoGit(repo, "status", "--porcelain")
		pr.Dirty = changes != ""
	}

	out, err := o.repoGH(repo, "repo", "view", "--json", "nameWithOwner,visibility")
	if err != nil {
		return pr, err
	}
	var view struct{ NameWithOwner, Visibility string }
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		return pr, fmt.Errorf("gh repo view: %w", err)
	}
	pr.Slug, pr.Public = view.NameWithOwner, strings.EqualFold(view.Visibility, "public")

	out, err = o.repoGH(repo, "pr", "list", "--head", t.Branch, "--state", "all", "--json", "number,url,body,state,headRefOid,isCrossRepository")
	if err != nil {
		return pr, err
	}
	var list []struct {
		Number                       int
		URL, Body, State, HeadRefOid string
		IsCrossRepository            bool
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return pr, fmt.Errorf("gh pr list: %w", err)
	}
	tip, err := o.repoGit(repo, "rev-parse", branch)
	if err != nil {
		return pr, err
	}
	merged := ""
	for _, x := range list {
		switch {
		case x.IsCrossRepository: // someone's fork, with a branch of this name
		case x.State == "OPEN":
			pr.Number, pr.URL, pr.Body = x.Number, x.URL, x.Body
		case x.State == "MERGED" && x.HeadRefOid == tip:
			merged = x.URL
		}
	}
	switch {
	case pr.URL != "":
	case merged != "":
		pr.Skip = "merged already: " + merged
	case pr.Commits == 0:
		pr.Skip = "no commits yet"
	}
	return pr, nil
}

// OpenTicketPRs pushes the branches, opens the pull requests that are
// missing, and has each one's description link to the others. It returns
// them. Run again after a failure, it goes on from there.
func (o *Orchestrator) OpenTicketPRs(plan TicketPRPlan) ([]TicketPR, error) {
	prs := plan.Active()
	if len(prs) == 0 {
		return nil, errors.New("there is nothing to open a pull request for")
	}
	branch := plan.Ticket.Branch
	// Push them all first: a branch origin refuses stops it before any
	// pull request is open.
	for _, pr := range prs {
		fmt.Fprintf(o.Log, "%s: pushing %s\n", pr.Repo, branch)
		if _, err := o.repoGit(pr.Repo, "push", "--quiet", "--set-upstream", "origin", "refs/heads/"+branch+":refs/heads/"+branch); err != nil {
			return nil, fmt.Errorf("%s: %w", pr.Repo, err)
		}
	}
	for i := range prs {
		pr := &prs[i]
		if pr.URL != "" {
			continue
		}
		args := []string{"pr", "create", "--head", branch, "--title", pr.Title, "--body", plan.Opts.Body}
		if plan.Opts.Base != "" {
			args = append(args, "--base", plan.Opts.Base)
		}
		if plan.Opts.Draft {
			args = append(args, "--draft")
		}
		out, err := o.repoGH(pr.Repo, args...)
		if err != nil {
			return prs, fmt.Errorf("%s: %w; run it again to go on from here", pr.Repo, err)
		}
		// gh prints the URL last, which ends in the number.
		lines := strings.Fields(out)
		if len(lines) > 0 {
			pr.URL = lines[len(lines)-1]
		}
		if pr.Number, err = strconv.Atoi(pr.URL[strings.LastIndex(pr.URL, "/")+1:]); err != nil {
			return prs, fmt.Errorf("%s: can't tell its pull request's number from %q", pr.Repo, out)
		}
		pr.Body = plan.Opts.Body
		fmt.Fprintf(o.Log, "%s: opened %s\n", pr.Repo, pr.URL)
	}
	if plan.Opts.NoLinks || len(prs) < 2 {
		return prs, nil
	}
	for i := range prs {
		pr := &prs[i]
		body := withPRLinks(pr.Body, plan.Ticket.Name, prs, i)
		if body == pr.Body {
			continue
		}
		if _, err := o.repoGH(pr.Repo, "api", "--silent", "--method", "PATCH", fmt.Sprintf("repos/%s/pulls/%d", pr.Slug, pr.Number), "--raw-field", "body="+body); err != nil {
			return prs, fmt.Errorf("%s: could not link the others from its description: %w; run it again to go on from here", pr.Repo, err)
		}
		pr.Body = body
	}
	return prs, nil
}

// withPRLinks is body with the ticket's list of pull requests at its end, or
// in place of the one it has. self is the index of body's own.
func withPRLinks(body, name string, prs []TicketPR, self int) string {
	// GitHub hands a description edited on the web back with CRLFs.
	body = strings.ReplaceAll(body, "\r\n", "\n")
	links := []string{prLinksStart, "**" + name + "** changes several repos:", ""}
	for i, pr := range prs {
		line := "- " + pr.URL
		if i == self {
			line = fmt.Sprintf("- %s#%d (this one)", pr.Slug, pr.Number)
		}
		links = append(links, line)
	}
	block := strings.Join(append(links, prLinksEnd), "\n")
	if start := strings.Index(body, prLinksStart); start >= 0 {
		if n := strings.Index(body[start:], prLinksEnd); n >= 0 {
			return body[:start] + block + body[start+n+len(prLinksEnd):]
		}
	}
	return strings.TrimLeft(strings.TrimRight(body, "\n")+"\n\n"+block, "\n")
}
