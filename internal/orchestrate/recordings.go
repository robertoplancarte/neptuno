package orchestrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/robertoplancarte/neptuno/internal/scaffold"
)

// RecordingsDir is the project folder that holds recordings: named folders
// of Playwright traces that `neptuno record` keeps of the tests someone
// picked, such as the ones that show a feature being worked on. Each is
// RecordingsDir/<name>, with a recording.json and a subfolder per repo
// whose tests it ran. It is under SharedTestsDir, which the playwright
// service already mounts, so its Trace Viewer opens them.
const RecordingsDir = SharedTestsDir + "/recordings"

// RecordingsViewerRoot names the recordings in Trace Viewer links, in place
// of a repo: they are in RecordingsDir.
const RecordingsViewerRoot = scaffold.RecordingsTraces

// RecordingFile is a recording's description, in its folder.
const RecordingFile = "recording.json"

// recordingsGitignore keeps the traces in RecordingsDir out of git, but not
// each recording's recording.json, so a team can share which tests make up
// a recording and re-record it.
const recordingsGitignore = "# Written by neptuno record: the traces stay out of git, each recording's\n# recording.json, which says which tests to run again, doesn't.\n*/*/\n"

// recordingName is what a recording's name may be: it is a folder and part
// of Trace Viewer links.
var recordingName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$`)

// ValidateRecordingName says why name can't name a recording, or nil.
func ValidateRecordingName(name string) error {
	if !recordingName.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("%q can't name a recording: use letters, digits, dots, dashes and underscores, starting with a letter or digit, such as checkout-saved-cards", name)
	}
	return nil
}

// RecordRun is one command a recording runs: a repo's tests, or, for repo
// SharedTraces, tests in SharedTestsDir that span repos.
type RecordRun struct {
	Repo    string   `json:"repo"`
	Command []string `json:"command"`
	// RecordedAt is when it last ran, and Status how it exited.
	RecordedAt time.Time `json:"recorded_at,omitzero"`
	Status     int       `json:"exit_status"`
	// Traces is how many traces it saved.
	Traces int `json:"traces"`
}

// Recording is a recording's recording.json.
type Recording struct {
	// Name is its folder's name; it isn't in the file.
	Name string `json:"-"`
	// About says what it shows, such as the feature being worked on.
	About string      `json:"about,omitempty"`
	Runs  []RecordRun `json:"runs"`
}

// RecordingFolder is a recording's folder, relative to the project root.
func RecordingFolder(name string) string {
	return filepath.Join(RecordingsDir, name)
}

// LoadRecording reads a recording's recording.json. A recording that
// doesn't exist yet comes back empty, with ok false.
func (o *Orchestrator) LoadRecording(name string) (rec Recording, ok bool, err error) {
	rec.Name = name
	b, err := os.ReadFile(o.Project.Path(filepath.Join(RecordingFolder(name), RecordingFile)))
	if errors.Is(err, fs.ErrNotExist) {
		return rec, false, nil
	} else if err != nil {
		return rec, false, err
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return rec, true, fmt.Errorf("%s: %w", filepath.Join(RecordingFolder(name), RecordingFile), err)
	}
	return rec, true, nil
}

// Recordings lists the recordings, by name.
func (o *Orchestrator) Recordings() ([]Recording, error) {
	entries, err := os.ReadDir(o.Project.Path(RecordingsDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var out []Recording
	var errs []error
	for _, e := range entries {
		if !e.IsDir() || ValidateRecordingName(e.Name()) != nil {
			continue
		}
		rec, _, err := o.LoadRecording(e.Name())
		if err != nil {
			errs = append(errs, err)
		}
		out = append(out, rec)
	}
	return out, errors.Join(errs...)
}

// ClearRecording deletes a recording's traces, keeping its folder.
func (o *Orchestrator) ClearRecording(name string) error {
	dir := o.Project.Path(RecordingFolder(name))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if e.IsDir() {
			errs = append(errs, os.RemoveAll(filepath.Join(dir, e.Name())))
		}
	}
	return errors.Join(errs...)
}

// SetRun puts run in rec, in place of its earlier run of the same repo, so
// a recording keeps one run per repo.
func (rec *Recording) SetRun(run RecordRun) {
	for i, r := range rec.Runs {
		if r.Repo == run.Repo {
			rec.Runs[i] = run
			return
		}
	}
	rec.Runs = append(rec.Runs, run)
}

// SaveRecording writes rec's recording.json, and RecordingsDir's
// .gitignore when it has none.
func (o *Orchestrator) SaveRecording(rec Recording) error {
	dir := o.Project.Path(RecordingFolder(rec.Name))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ignore := o.Project.Path(filepath.Join(RecordingsDir, ".gitignore"))
	if _, err := os.Stat(ignore); errors.Is(err, fs.ErrNotExist) {
		if err := os.WriteFile(ignore, []byte(recordingsGitignore), 0o644); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, RecordingFile), append(b, '\n'), 0o644)
}

// TraceSnapshot is what a TracesDir held before a run, so CollectTraces
// can tell which traces the run saved.
type TraceSnapshot map[string]fileStamp

type fileStamp struct {
	mod  time.Time
	size int64
}

// SnapshotTraces notes the traces of repo, or of SharedTraces, as they are
// now.
func (o *Orchestrator) SnapshotTraces(repo string) TraceSnapshot {
	snap := TraceSnapshot{}
	list, _ := readTraces(repo, o.Project.Path(TracesFolder(repo)), maxTraceDepth)
	for _, t := range list {
		snap[t.File] = stamp(t.Path)
	}
	return snap
}

func stamp(path string) fileStamp {
	st, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{st.ModTime(), st.Size()}
}

// NewTraces lists the traces repo's TracesDir gained or changed since
// before was taken: the ones a run saved.
func (o *Orchestrator) NewTraces(repo string, before TraceSnapshot) ([]Trace, error) {
	list, err := readTraces(repo, o.Project.Path(TracesFolder(repo)), maxTraceDepth)
	var out []Trace
	for _, t := range list {
		if was, ok := before[t.File]; ok && was == stamp(t.Path) {
			continue
		}
		out = append(out, t)
	}
	return out, err
}

// CollectTraces copies traces, each with the .json beside it, into the
// recording's subfolder for repo, after emptying that subfolder: the
// traces of the repo's earlier run there are replaced.
func (o *Orchestrator) CollectTraces(name, repo string, traces []Trace) error {
	dest := o.Project.Path(filepath.Join(RecordingFolder(name), repo))
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	for _, t := range traces {
		to := filepath.Join(dest, filepath.FromSlash(t.File))
		if err := copyFile(t.Path, to); err != nil {
			return err
		}
		json := strings.TrimSuffix(t.Path, ".zip") + ".json"
		if _, err := os.Stat(json); err == nil {
			if err := copyFile(json, strings.TrimSuffix(to, ".zip")+".json"); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyFile(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	// Keep the trace's time, which the dashboard shows when no .json does.
	if st, err := os.Stat(from); err == nil {
		_ = os.Chtimes(to, st.ModTime(), st.ModTime())
	}
	return nil
}

// RecordingTraces lists the traces in every recording, by recording, each
// in the order its tests ran, with Recording set and Repo the subfolder of
// the run that saved it.
func (o *Orchestrator) RecordingTraces() ([]Trace, error) {
	recs, err := o.Recordings()
	errs := []error{err}
	var all []Trace
	for _, rec := range recs {
		dir := o.Project.Path(RecordingFolder(rec.Name))
		entries, err := os.ReadDir(dir)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			list, err := readTraces(e.Name(), filepath.Join(dir, e.Name()), maxTraceDepth)
			if err != nil {
				errs = append(errs, err)
			}
			for i := range list {
				list[i].Recording = rec.Name
			}
			all = append(all, list...)
		}
	}
	// A run's traces in the order the tests ran, which is the order to
	// watch them in.
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Recording != all[j].Recording {
			return all[i].Recording < all[j].Recording
		}
		return all[i].Finished.Before(all[j].Finished)
	})
	return all, errors.Join(errs...)
}

// RecordingsServed reports whether the playwright service, as compose.yml
// runs it, serves recordings and past runs in its Trace Viewer, and can
// write tests/ to run the tests that span repos: projects made before
// recordings existed serve only the repos' and shared traces.
func (o *Orchestrator) RecordingsServed() bool {
	b, err := os.ReadFile(o.Project.Path("compose.yml"))
	if err != nil {
		return true
	}
	c := string(b)
	return !strings.Contains(c, "playwright-traces") || strings.Contains(c, HistoryViewerRoot)
}
