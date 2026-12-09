package orchestrate

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/scaffold"
)

// PlaywrightService is the shared service that runs the browsers repos'
// system tests drive, and the Trace Viewer that opens their traces.
const PlaywrightService = "playwright"

// TracesDir is where, inside a repo, its system tests save Playwright
// traces: the rails stack's playwright option saves each test's as
// <test>.zip, next to a <test>.json describing the run.
const TracesDir = "tmp/playwright-traces"

// SharedTraces is the Repo of the traces tests that span several repos
// save, which live outside any one repo: in SharedTestsDir's TracesDir. It
// is the name environments/_shared reserves, so no repo can take it.
const SharedTraces = scaffold.SharedTraces

// SharedTestsDir is the project folder for tests that span several repos,
// such as a Playwright suite that signs up in one app and checks out in
// another. Its traces go to tests/tmp/playwright-traces.
const SharedTestsDir = "tests"

// maxTraces is how many traces Traces lists per folder, newest first.
const maxTraces = 200

// maxTraceDepth is how deep under a TracesDir Traces looks for traces: test
// runners such as @playwright/test save each test's in its own folder.
const maxTraceDepth = 4

// Trace is one Playwright trace a repo's system test saved.
type Trace struct {
	// Repo is the repo whose test saved it, or SharedTraces for a test
	// that spans repos.
	Repo string
	// Recording is the recording that keeps it, or "" for a trace in its
	// repo's TracesDir.
	Recording string
	// Run is, for a past run in HistoryDir, its folder there, such as
	// shop/CheckoutTest_test_paying/20261209T101500Z-abc1234, and Commits
	// the commits the code it ran was at, by repo, or SharedTraces for the
	// project's own: a repo's test's repo, and for an integration test in
	// SharedTestsDir every repo's and the project's.
	Run     string
	Commits map[string]Commit
	// Test names the test, such as CheckoutTest#test_paying_by_card.
	Test string
	// Result is how the test went: passed, failed, error or skipped, or ""
	// when nothing says.
	Result string
	// Location is the test's file and line in the repo, such as
	// test/system/checkout_test.rb:12, when known.
	Location string
	// Failure is the start of the failure message of a test that failed.
	Failure string
	// Tags are the test's Playwright tags, such as @predeploy.
	Tags []string
	// File is the trace's path in its TracesDir, with forward slashes, such
	// as CheckoutTest_test_paying.zip or checkout-chromium/trace.zip, and
	// Path its full path on this machine.
	File, Path string
	// Finished is when the test ended, and Duration how long it ran.
	Finished time.Time
	Duration time.Duration
	// Size is the trace file's size in bytes.
	Size int64
}

// Failed reports whether the trace is of a test that failed or errored.
func (t Trace) Failed() bool { return t.Result == "failed" || t.Result == "error" }

// Shared reports whether the trace is of a test that spans repos.
func (t Trace) Shared() bool { return t.Repo == SharedTraces }

// ViewerPath is where the playwright service's trace server finds the
// trace: the root of its Trace Viewer link, a repo, SharedTraces or
// RecordingsViewerRoot, and the file's path under it, with forward slashes.
func (t Trace) ViewerPath() (root, file string) {
	if t.Run != "" {
		return HistoryViewerRoot, t.Run + "/" + t.File
	}
	if t.Recording != "" {
		return RecordingsViewerRoot, t.Recording + "/" + t.Repo + "/" + t.File
	}
	return t.Repo, t.File
}

// Folder is the trace's folder in the project, relative to its root.
func (t Trace) Folder() string {
	if t.Run != "" {
		return filepath.Join(HistoryDir, filepath.FromSlash(t.Run))
	}
	if t.Recording != "" {
		return filepath.Join(RecordingFolder(t.Recording), t.Repo)
	}
	return TracesFolder(t.Repo)
}

// TracesFolder is where the traces of repo, or of SharedTraces, are saved,
// relative to the project root, such as repos/shop/tmp/playwright-traces.
func TracesFolder(repo string) string {
	if repo == SharedTraces {
		return filepath.Join(SharedTestsDir, TracesDir)
	}
	return filepath.Join("repos", repo, TracesDir)
}

// UsesPlaywright reports whether a repo's system tests drive the playwright
// service's browsers: its container depends on the service, or, for a repo
// run on the host, neptuno.yml lists it in its depends_on.
func UsesPlaywright(p *project.Project, repo string) bool {
	if !p.IsRepo(repo) {
		return false
	}
	deps := p.Services[repo].DependsOn
	if p.RunMode(repo) == project.RunHost {
		deps = p.Config.Repos[repo].DependsOn
	}
	return slices.Contains(deps, PlaywrightService)
}

// PlaywrightRepos lists the repos that use Playwright, sorted.
func (o *Orchestrator) PlaywrightRepos() []string {
	var out []string
	for _, r := range o.Project.Repos {
		if UsesPlaywright(o.Project, r) {
			out = append(out, r)
		}
	}
	return out
}

// Traces lists the Playwright traces in the TracesDir of every repo that
// uses Playwright, and those of the tests that span repos, in
// SharedTestsDir, newest first, then those of every recording, by
// recording, each in the order its tests ran.
func (o *Orchestrator) Traces() ([]Trace, error) {
	var all []Trace
	var errs []error
	for _, repo := range append(o.PlaywrightRepos(), SharedTraces) {
		list, err := readTraces(repo, o.Project.Path(TracesFolder(repo)), maxTraceDepth)
		if err != nil {
			errs = append(errs, err)
		}
		sortTraces(list)
		if len(list) > maxTraces {
			list = list[:maxTraces]
		}
		all = append(all, list...)
	}
	sortTraces(all)
	recorded, err := o.recordingTraces()
	return append(all, recorded...), errors.Join(append(errs, err)...)
}

// sortTraces puts the newest first.
func sortTraces(all []Trace) {
	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].Finished.Equal(all[j].Finished) {
			return all[i].Finished.After(all[j].Finished)
		}
		return all[i].Repo+all[i].Test < all[j].Repo+all[j].Test
	})
}

// traceInfo is the .json the rails stack saves next to each trace.
type traceInfo struct {
	Test       string   `json:"test"`
	Result     string   `json:"result"`
	Location   string   `json:"location"`
	FinishedAt string   `json:"finished_at"`
	Duration   float64  `json:"duration"`
	Failure    string   `json:"failure"`
	Tags       []string `json:"tags,omitempty"`
}

// readTraces reads the traces in one repo's folder, and its subfolders: each
// .zip, with what the .json of the same name says about it. A trace without
// one, such as a test suite of another stack saved, is named after its
// file, or after its folder when the file is only trace.zip, as
// @playwright/test names them.
func readTraces(repo, dir string, depth int) ([]Trace, error) {
	var out []Trace
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			if path == dir && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			if path == dir {
				return err
			}
			return nil
		}
		name := e.Name()
		rel, _ := filepath.Rel(dir, path)
		if e.IsDir() {
			if path != dir && (strings.HasPrefix(name, ".") || strings.Count(filepath.ToSlash(rel), "/") >= depth-1) {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".zip") || strings.HasPrefix(name, ".") || !e.Type().IsRegular() {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		base := strings.TrimSuffix(rel, ".zip")
		test := base
		if name == "trace.zip" && strings.Contains(base, "/") {
			test = strings.TrimSuffix(base, "/trace")
		}
		t := Trace{Repo: repo, Test: test, File: rel, Path: path, Finished: info.ModTime(), Size: info.Size()}
		if b, err := os.ReadFile(strings.TrimSuffix(path, ".zip") + ".json"); err == nil {
			var ti traceInfo
			if json.Unmarshal(b, &ti) == nil {
				if ti.Test != "" {
					t.Test = ti.Test
				}
				t.Result, t.Location, t.Failure, t.Tags = ti.Result, ti.Location, strings.TrimSpace(ti.Failure), ti.Tags
				if at, err := time.Parse(time.RFC3339, ti.FinishedAt); err == nil {
					t.Finished = at
				}
				t.Duration = time.Duration(ti.Duration * float64(time.Second))
			}
		}
		out = append(out, t)
		return nil
	})
	return out, err
}
