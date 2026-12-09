package orchestrate

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestHistoryKeepsRunsWithTheirCommits(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	o := tracesProject(t)
	repo := o.Project.Path("repos/shop")
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-qm", "Add checkout")
	first := gitIn(t, repo, "rev-parse", "HEAD")

	list, _ := readTraces("shop", o.Project.Path(TracesFolder("shop")), maxTraceDepth)
	var paying Trace
	for _, tr := range list {
		if tr.Test == "CheckoutTest#test_paying" {
			paying = tr
		}
	}
	if err := o.ArchiveTraces("shop", []Trace{paying}); err != nil {
		t.Fatal(err)
	}

	// A fix, run again; then an uncommitted change.
	write(t, filepath.Join(repo, "app.rb"), "fixed")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-qm", "Fix paying")
	second := gitIn(t, repo, "rev-parse", "HEAD")
	paying.Result, paying.Finished = "passed", paying.Finished.Add(time.Hour)
	if err := o.ArchiveTraces("shop", []Trace{paying}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, "app.rb"), "changed")
	if c := o.CommitOf("shop"); c.SHA != second || !c.Dirty || c.Branch != "main" || c.Subject != "Fix paying" {
		t.Errorf("CommitOf = %+v", c)
	}

	hist, err := o.History()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range hist {
		c, ok := h.Commits["shop"]
		if !ok || len(h.Commits) != 1 {
			t.Fatalf("%s has commits %v", h.Run, h.Commits)
		}
		got = append(got, fmt.Sprintf("%s %s %s %s", h.Test, h.Result, c.Short(), c.Subject))
	}
	want := []string{
		"CheckoutTest#test_paying passed " + second[:7] + " Fix paying",
		"CheckoutTest#test_paying failed " + first[:7] + " Add checkout",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("history = %q, want %q", got, want)
	}
	root, file := hist[0].ViewerPath()
	if root != "_history" || !strings.HasPrefix(file, "shop/CheckoutTest_test_paying/20261126T110000Z-"+second[:7]+"/trace.zip") {
		t.Errorf("viewer path %s %s", root, file)
	}
	if hist[1].Location != "test/system/checkout_test.rb:4" || !strings.Contains(hist[1].Failure, "Paid") {
		t.Errorf("history lost the test's details: %+v", hist[1])
	}

	between, err := o.CommitsBetween("shop", first, second)
	if err != nil || len(between) != 1 || !strings.HasSuffix(between[0], "Fix paying") {
		t.Errorf("CommitsBetween = %q, %v", between, err)
	}
	if b, _ := os.ReadFile(o.Project.Path(HistoryDir, ".gitignore")); !strings.Contains(string(b), "*") {
		t.Errorf("history isn't gitignored: %q", b)
	}
}

func TestHistoryKeepsTheNewestRuns(t *testing.T) {
	o := tracesProject(t)
	list, _ := readTraces("shop", o.Project.Path(TracesFolder("shop")), maxTraceDepth)
	tr := list[0]
	start := tr.Finished
	for i := range maxHistory + 3 {
		tr.Finished = start.Add(time.Duration(i) * time.Minute)
		if err := o.ArchiveTraces("shop", []Trace{tr}); err != nil {
			t.Fatal(err)
		}
	}
	hist, _ := o.History()
	if len(hist) != maxHistory || !hist[0].Finished.Equal(start.Add((maxHistory+2)*time.Minute)) {
		t.Errorf("kept %d runs, newest %v", len(hist), hist[0].Finished)
	}
}

func TestSharedRun(t *testing.T) {
	o := tracesProject(t)
	got, err := o.SharedRun([]string{"npx", "playwright", "test", "checkout.spec.ts:8"})
	if err != nil {
		t.Fatal(err)
	}
	want := "cd /tests && { [ -d node_modules ] || [ ! -f package.json ] || npm install --no-audit --no-fund; } && npx playwright test checkout.spec.ts:8 --trace on --output tmp/playwright-traces --reporter list,./tmp/neptuno-reporter.cjs"
	if len(got) != 3 || got[2] != want {
		t.Errorf("SharedRun = %q, want %q", got, want)
	}
	if b, err := os.ReadFile(o.Project.Path("tests/tmp/neptuno-reporter.cjs")); err != nil || !strings.Contains(string(b), "onTestEnd") {
		t.Errorf("reporter: %v", err)
	}
	// tests/ gets the files it starts with.
	for _, f := range []string{"tests/package.json", "tests/playwright.config.ts", "tests/support/apps.ts"} {
		if _, err := os.Stat(o.Project.Path(f)); err != nil {
			t.Error(err)
		}
	}
	if got, _ := o.SharedRun([]string{"npm test"}); !strings.HasSuffix(got[2], "} && npm test") {
		t.Errorf("SharedRun of a shell command = %q", got)
	}
}

func TestHistoryOfAnIntegrationTestKeepsEveryRepoCommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	o := tracesProject(t)
	for _, dir := range []string{o.Project.Path("repos/shop"), o.Project.Root} {
		gitIn(t, dir, "init", "-q", "-b", "main")
		gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "Start")
	}
	list, _ := readTraces(SharedTraces, o.Project.Path(TracesFolder(SharedTraces)), maxTraceDepth)
	if err := o.ArchiveTraces(SharedTraces, list); err != nil {
		t.Fatal(err)
	}
	hist, _ := o.History()
	if len(hist) != 1 {
		t.Fatalf("history = %+v", hist)
	}
	c := hist[0].Commits
	// shop and the project are in git; api and docs aren't.
	if _, ok := c["shop"]; !ok || len(c) != 2 || c[SharedTraces].Subject != "Start" {
		t.Errorf("commits = %+v", c)
	}
}
