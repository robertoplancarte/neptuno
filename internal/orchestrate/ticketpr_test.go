package orchestrate

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// ghRunner fakes GitHub for gitRunner: it keeps the pull requests opened, by
// repo.
type ghRunner struct {
	gitRunner
	calls  []string
	bodies map[string]string
	// list is what `gh pr list` answers, by repo; [] when missing.
	list map[string]string
	// fail has `gh pr create` fail in this repo.
	fail string
}

func (r *ghRunner) Output(dir, name string, args ...string) (string, error) {
	if name != "gh" {
		return r.gitRunner.Output(dir, name, args...)
	}
	repo := filepath.Base(dir)
	r.calls = append(r.calls, repo+" "+strings.Join(args[:2], " "))
	switch args[0] + " " + args[1] {
	case "repo view":
		visibility := "PRIVATE"
		if repo == "web" {
			visibility = "PUBLIC"
		}
		return fmt.Sprintf(`{"nameWithOwner":"acme/%s","visibility":%q}`, repo, visibility), nil
	case "pr list":
		if out := r.list[repo]; out != "" {
			return out, nil
		}
		return "[]", nil
	case "pr create":
		if r.fail == repo {
			return "", fmt.Errorf("refused")
		}
		r.calls[len(r.calls)-1] += " " + args[5]
		return "https://github.com/acme/" + repo + "/pull/7", nil
	case "api --silent":
		r.bodies[repo] = strings.TrimPrefix(args[len(args)-1], "body=")
		return "", nil
	}
	return "", fmt.Errorf("unexpected gh %v", args)
}

func TestTicketPRs(t *testing.T) {
	o, f, git := ticketSetup(t)
	gh := &ghRunner{gitRunner: gitRunner{f}, bodies: map[string]string{}, list: map[string]string{}}
	o.Runner = gh
	upstream := map[string]string{}
	for _, repo := range []string{"api", "web"} {
		upstream[repo] = t.TempDir()
		git(repo, "clone", "--quiet", "--bare", ".", upstream[repo])
		git(repo, "remote", "add", "origin", upstream[repo])
	}
	newTicket(t, o, "A-1", "api", "web")

	// Without commits there is nothing to open.
	plan, err := o.PlanTicketPRs("A-1", TicketPROptions{})
	if err != nil || len(plan.Active()) != 0 {
		t.Fatalf("plan = %+v, %v, want nothing to do", plan, err)
	}
	if _, err := o.OpenTicketPRs(plan); err == nil {
		t.Error("opened pull requests for nothing")
	}

	for _, repo := range []string{"api", "web"} {
		git(repo, "switch", "--quiet", "A-1")
		git(repo, "commit", "--quiet", "--allow-empty", "-m", "Add cards")
		git(repo, "commit", "--quiet", "--allow-empty", "-m", "Fix cards")
	}
	write(t, o.Project.Path("repos/web/new"), "")
	plan, err = o.PlanTicketPRs("A-1", TicketPROptions{Body: "Cards."})
	if err != nil {
		t.Fatal(err)
	}
	if pr := plan.PRs[1]; pr.Commits != 2 || pr.Title != "A-1: Add cards" || !pr.Dirty {
		t.Errorf("web's = %+v", pr)
	}
	if got := plan.Exposes(); len(got) != 1 || got[0] != "acme/api" {
		t.Errorf("exposes %v, want acme/api, which web's public one would name", got)
	}

	gh.fail, gh.calls = "web", nil
	if _, err := o.OpenTicketPRs(plan); err == nil || !strings.Contains(err.Error(), "run it again") {
		t.Errorf("err = %v", err)
	}
	// The next run finds api's and opens only web's.
	gh.fail, gh.calls = "", nil
	gh.list["api"] = `[{"number":7,"url":"https://github.com/acme/api/pull/7","body":"Cards.\r\n","state":"OPEN"},{"number":9,"url":"fork","state":"OPEN","isCrossRepository":true}]`
	if plan, err = o.PlanTicketPRs("A-1", TicketPROptions{Body: "Cards."}); err != nil {
		t.Fatal(err)
	}
	prs, err := o.OpenTicketPRs(plan)
	if err != nil || len(prs) != 2 || prs[1].URL != "https://github.com/acme/web/pull/7" {
		t.Fatalf("prs = %+v, %v", prs, err)
	}
	calls := strings.Join(gh.calls, "\n")
	if strings.Contains(calls, "api pr create") || !strings.Contains(calls, "web pr create A-1: Add cards") {
		t.Errorf("gh calls:\n%s", calls)
	}
	want := "Cards.\n\n" + prLinksStart + "\n**A-1** changes several repos:\n\n- acme/api#7 (this one)\n- https://github.com/acme/web/pull/7\n" + prLinksEnd
	if gh.bodies["api"] != want {
		t.Errorf("api's description:\n%s\nwant:\n%s", gh.bodies["api"], want)
	}
	if git("api", "rev-parse", "origin/A-1") != git("api", "rev-parse", "A-1") {
		t.Error("api's branch was not pushed")
	}
	// Linking again changes nothing, and keeps what follows the links.
	if got := withPRLinks(want+"\nmore", "A-1", prs, 0); got != want+"\nmore" {
		t.Errorf("links added twice:\n%s", got)
	}

	// A squash-merged branch isn't opened again.
	gh.list["api"] = `[{"url":"u","state":"MERGED","headRefOid":"` + git("api", "rev-parse", "A-1") + `"}]`
	if plan, _ = o.PlanTicketPRs("A-1", TicketPROptions{}); !strings.Contains(plan.PRs[0].Skip, "merged already") {
		t.Errorf("api's = %+v, want it skipped", plan.PRs[0])
	}
}
