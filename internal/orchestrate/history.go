package orchestrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/robertoplancarte/neptuno/internal/procfile"
	"github.com/robertoplancarte/neptuno/internal/scaffold"
)

// HistoryDir keeps the past runs of every test that neptuno record or
// neptuno retest ran: HistoryDir/<repo>/<test>/<run>/, with the run's
// trace.zip, a trace.json saying how the test went and a commits.json
// naming the commits the code was at. git ignores it.
const HistoryDir = SharedTestsDir + "/history"

// HistoryViewerRoot names past runs in Trace Viewer links, in place of a
// repo: they are in HistoryDir.
const HistoryViewerRoot = scaffold.HistoryTraces

// maxHistory is how many runs of each test HistoryDir keeps.
const maxHistory = 20

// Commit is the commit a repo was at when a test ran.
type Commit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject,omitempty"`
	Branch  string `json:"branch,omitempty"`
	// Dirty says the repo had uncommitted changes too.
	Dirty bool `json:"dirty,omitempty"`
}

// Short is the commit's abbreviated SHA, or "" when there is none.
func (c Commit) Short() string {
	if len(c.SHA) > 7 {
		return c.SHA[:7]
	}
	return c.SHA
}

// RepoDir is where repo's code is, relative to the project root, or, for
// SharedTraces, the project's own folder.
func RepoDir(repo string) string {
	if repo == SharedTraces {
		return "."
	}
	return filepath.Join("repos", repo)
}

// CommitOf is the commit repo is at now, or a zero Commit when its folder
// isn't in git.
func (o *Orchestrator) CommitOf(repo string) Commit {
	dir := o.Project.Path(RepoDir(repo))
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	// A repo that isn't its own git repository would show the project's.
	top, want := git("rev-parse", "--show-toplevel"), dir
	if t, err := filepath.EvalSymlinks(top); err == nil {
		top = t
	}
	if w, err := filepath.EvalSymlinks(dir); err == nil {
		want = w
	}
	if top == "" || filepath.Clean(top) != filepath.Clean(want) {
		return Commit{}
	}
	c := Commit{SHA: git("rev-parse", "HEAD")}
	if c.SHA == "" {
		return Commit{}
	}
	c.Subject = git("log", "-1", "--format=%s")
	if b := git("rev-parse", "--abbrev-ref", "HEAD"); b != "HEAD" {
		c.Branch = b
	}
	c.Dirty = git("status", "--porcelain", "--untracked-files=no") != ""
	return c
}

// commitsFor are the commits the code a run of repo's tests drives is at:
// the repo's, or, for the integration tests in SharedTestsDir, every repo's
// and the project's own, under SharedTraces. Folders not in git are left
// out.
func (o *Orchestrator) commitsFor(repo string) map[string]Commit {
	out := map[string]Commit{}
	repos := []string{repo}
	if repo == SharedTraces {
		repos = append(append([]string(nil), o.Project.Repos...), SharedTraces)
	}
	for _, r := range repos {
		if c := o.CommitOf(r); c.SHA != "" {
			out[r] = c
		}
	}
	return out
}

// CommitsBetween lists the commits repo gained from one SHA to another,
// newest first, as "<short sha> <subject>".
func (o *Orchestrator) CommitsBetween(repo, from, to string) ([]string, error) {
	if from == "" || to == "" || from == to {
		return nil, nil
	}
	out, err := exec.Command("git", "-C", o.Project.Path(RepoDir(repo)), "log", "--format=%h %s", "--max-count=50", from+".."+to).Output()
	if err != nil {
		return nil, fmt.Errorf("git log %s..%s: %w", from, to, err)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

// slugPart is what a test's folder in HistoryDir keeps of its name.
var slugPart = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// testSlug is a test's folder name in HistoryDir.
func testSlug(test string) string {
	s := strings.Trim(slugPart.ReplaceAllString(test, "_"), "_.-")
	// Folder names and Trace Viewer links can't hold "..".
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", ".")
	}
	if len(s) > 120 {
		s = s[:120]
	}
	if s == "" {
		s = "test"
	}
	return s
}

// ArchiveTraces adds traces, saved by a run of repo's tests, to each test's
// history, with the commit repo is at, and drops each test's oldest runs
// past maxHistory.
func (o *Orchestrator) ArchiveTraces(repo string, traces []Trace) error {
	if len(traces) == 0 {
		return nil
	}
	root := o.Project.Path(HistoryDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	ignore := filepath.Join(root, ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, fs.ErrNotExist) {
		if err := os.WriteFile(ignore, []byte("# Written by neptuno: tests' past runs stay out of git.\n*\n"), 0o644); err != nil {
			return err
		}
	}
	commits := o.commitsFor(repo)
	cb, err := json.MarshalIndent(commits, "", "  ")
	if err != nil {
		return err
	}
	suffix := ""
	if c, ok := commits[repo]; ok && len(commits) == 1 {
		suffix = "-" + c.Short()
	}
	var errs []error
	for _, t := range traces {
		run := t.Finished.UTC().Format("20060102T150405Z") + suffix
		testDir := filepath.Join(root, repo, testSlug(t.Test))
		dir := filepath.Join(testDir, run)
		if err := copyFile(t.Path, filepath.Join(dir, "trace.zip")); err != nil {
			errs = append(errs, err)
			continue
		}
		info, _ := json.MarshalIndent(traceInfo{
			Test: t.Test, Result: t.Result, Location: t.Location, Failure: t.Failure,
			FinishedAt: t.Finished.UTC().Format(time.RFC3339), Duration: t.Duration.Seconds(), Tags: t.Tags,
		}, "", "  ")
		errs = append(errs,
			os.WriteFile(filepath.Join(dir, "trace.json"), append(info, '\n'), 0o644),
			os.WriteFile(filepath.Join(dir, "commits.json"), append(cb, '\n'), 0o644),
			pruneRuns(testDir))
	}
	return errors.Join(errs...)
}

// pruneRuns keeps a test's newest maxHistory runs. Run folders start with
// their time, so they sort oldest first.
func pruneRuns(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var runs []string
	for _, e := range entries {
		if e.IsDir() {
			runs = append(runs, e.Name())
		}
	}
	sort.Strings(runs)
	var errs []error
	for len(runs) > maxHistory {
		errs = append(errs, os.RemoveAll(filepath.Join(dir, runs[0])))
		runs = runs[1:]
	}
	return errors.Join(errs...)
}

// History lists the past runs of every test, newest first. Each is a Trace
// with Run set and Commits, when known.
func (o *Orchestrator) History() ([]Trace, error) {
	root := o.Project.Path(HistoryDir)
	var out []Trace
	repos, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	for _, r := range repos {
		if !r.IsDir() {
			continue
		}
		tests, _ := os.ReadDir(filepath.Join(root, r.Name()))
		for _, tt := range tests {
			if !tt.IsDir() {
				continue
			}
			runs, _ := os.ReadDir(filepath.Join(root, r.Name(), tt.Name()))
			for _, run := range runs {
				dir := filepath.Join(root, r.Name(), tt.Name(), run.Name())
				list, _ := readTraces(r.Name(), dir, 1)
				for _, t := range list {
					if t.File != "trace.zip" {
						continue
					}
					t.Run = r.Name() + "/" + tt.Name() + "/" + run.Name()
					t.Test = strings.TrimSuffix(t.Test, "/trace")
					if b, err := os.ReadFile(filepath.Join(dir, "commits.json")); err == nil {
						var c map[string]Commit
						if json.Unmarshal(b, &c) == nil && len(c) > 0 {
							t.Commits = c
						}
					}
					out = append(out, t)
				}
			}
		}
	}
	sortTraces(out)
	return out, nil
}

// reporterFile is the Playwright reporter neptuno gives @playwright/test
// runs of the tests that span repos, in SharedTestsDir: it saves a .json
// beside each test's trace saying how it went and where the test is, so the
// dashboard can name it and run it again.
const reporterFile = "tmp/neptuno-reporter.cjs"

const reporter = `// Written by neptuno before each run of these tests; edits are lost.
const fs = require("fs"), path = require("path");
class NeptunoReporter {
  onTestEnd(test, result) {
    const trace = result.attachments.find((a) => a.name === "trace" && a.path);
    if (!trace) return;
    const status = { passed: "passed", skipped: "skipped", failed: "failed", timedOut: "failed", interrupted: "error" }[result.status] || result.status;
    const message = result.error && (result.error.message || result.error.value);
    const info = {
      test: [path.basename(test.location.file), ...test.titlePath().slice(3)].join(" › "),
      result: status,
      location: path.relative(process.cwd(), test.location.file) + ":" + test.location.line,
      finished_at: new Date(result.startTime.getTime() + result.duration).toISOString().replace(/\.\d+Z$/, "Z"),
      duration: result.duration / 1000,
      failure: message ? String(message).replace(/\x1b\[[0-9;]*m/g, "").split("\n").slice(0, 5).join("\n") : undefined,
      tags: test.tags && test.tags.length ? test.tags : undefined,
    };
    fs.writeFileSync(trace.path.replace(/\.zip$/, ".json"), JSON.stringify(info, null, 2));
  }
}
module.exports = NeptunoReporter;
`

// prepareSharedTests makes sure tests/ has what its tests need and that git
// ignores it.
func (o *Orchestrator) prepareSharedTests() error {
	notes, err := scaffold.PrepareSharedTests(o.Project.Root)
	for _, n := range notes {
		fmt.Fprintln(o.Log, n)
	}
	return err
}

// SharedRun is how a command of the integration tests in SharedTestsDir
// runs: in the playwright service, in /tests, after installing
// package.json's packages there the first time. A command that starts with
// npx playwright test gets --trace on, the shared TracesDir as its output
// folder, and neptuno's reporter, which it writes first, as it does the
// files tests/ starts with that it lacks.
func (o *Orchestrator) SharedRun(command []string) ([]string, error) {
	if err := o.prepareSharedTests(); err != nil {
		return nil, err
	}
	if len(command) >= 3 && command[0] == "npx" && command[1] == "playwright" && command[2] == "test" {
		path := o.Project.Path(SharedTestsDir, reporterFile)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(reporter), 0o644); err != nil {
			return nil, err
		}
		command = append(append([]string(nil), command...), "--trace", "on", "--output", TracesDir, "--reporter", "list,./"+reporterFile)
	}
	script := "cd /" + SharedTestsDir + " && { [ -d node_modules ] || [ ! -f package.json ] || npm install --no-audit --no-fund; } && "
	if len(command) == 1 {
		script += command[0]
	} else {
		quoted := make([]string, len(command))
		for i, a := range command {
			quoted[i] = procfile.Quote(a)
		}
		script += strings.Join(quoted, " ")
	}
	return []string{"sh", "-c", script}, nil
}

// RetestCommand is the command that runs tests again, by their locations:
// a repo's with bin/rails test, and those that span repos with npx
// playwright test.
func RetestCommand(repo string, locations []string) []string {
	if repo == SharedTraces {
		return append([]string{"npx", "playwright", "test"}, locations...)
	}
	return append([]string{"bin/rails", "test"}, locations...)
}
