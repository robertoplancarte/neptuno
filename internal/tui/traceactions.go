package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/robertoplancarte/neptuno/internal/orchestrate"
)

// traceTail is how many lines of a re-run's output the trace and folder
// panels show.
const traceTail = 8

// rerun is how the dashboard runs a trace's test, or a folder's tests,
// again: a neptuno command run in the background, whose output goes to the
// Logs tab of each of targets. A non-empty note says why it can't.
type rerun struct {
	label   string
	targets []string
	args    []string
	note    string
}

// testsAction is the pseudo-target that carries a folder's re-run, which
// its panel shows.
func testsAction(folder string) string { return "traces:" + folder }

// traceRerun runs the trace's test again, keeping its trace: in a
// recording, the whole recording, so it keeps one run per repo.
func (m *dashboard) traceRerun(t orchestrate.Trace) rerun {
	if t.Recording != "" {
		return m.recordingRerun(t.Recording)
	}
	r := rerun{label: "Run " + traceTest(t) + " again, adding it to its history", targets: m.retestTargets(t.Repo)}
	if t.Location == "" {
		r.note = "its trace doesn't say where the test is"
		return r
	}
	r.args = []string{"retest", where(t.Repo), t.Location}
	return r
}

// recordingRerun records a recording again.
func (m *dashboard) recordingRerun(name string) rerun {
	r := rerun{label: "Record " + name + " again, with what the code does now", targets: []string{testsAction(recordingPrefix + name)}}
	for _, run := range m.recordings[name].Runs {
		if run.Repo != orchestrate.SharedTraces {
			r.targets = append(r.targets, run.Repo)
		}
	}
	if len(m.recordings[name].Runs) == 0 {
		r.note = "it has no runs to record again"
		return r
	}
	r.args = []string{"record", name}
	return r
}

// folderRerun runs a folder's tests again: a recording's, or the failed
// tests of a repo's folder.
func (m *dashboard) folderRerun(it traceItem) rerun {
	if name, ok := recordingOf(it.folder); ok {
		return m.recordingRerun(name)
	}
	r := rerun{label: "Run " + folderName(it.folder) + "'s failed tests again, adding them to their history", targets: m.retestTargets(it.folder)}
	var locations []string
	for _, t := range m.folderTraces(it.folder) {
		if t.Failed() && t.Location != "" {
			locations = append(locations, t.Location)
		}
	}
	if len(locations) == 0 {
		r.note = "no failed test says where it is"
		return r
	}
	r.args = append([]string{"retest", where(it.folder)}, locations...)
	return r
}

// retestTargets are the rows a re-run of repo's tests, or of the tests
// that span repos, keeps busy: the repo, or the playwright service they
// run in, and the folder's own, which its panels show.
func (m *dashboard) retestTargets(repo string) []string {
	if repo == orchestrate.SharedTraces {
		return []string{orchestrate.PlaywrightService, testsAction(repo)}
	}
	return []string{repo, testsAction(repo)}
}

// folderTraces are the traces in a folder of the Traces list.
func (m *dashboard) folderTraces(folder string) []orchestrate.Trace {
	var out []orchestrate.Trace
	for _, t := range m.traces {
		if folderKey(t) == folder {
			out = append(out, t)
		}
	}
	return out
}

// startRerun starts r, or says why it can't.
func (m *dashboard) startRerun(r rerun) tea.Cmd {
	if r.note != "" {
		m.message = warnStyle.Render("can't: " + r.note)
		return nil
	}
	return m.run(strings.Join(r.args[:min(2, len(r.args))], " "), r.targets, r.args...)
}

// deletion is what deleting a trace or a folder removes: files, and whole
// folders.
type deletion struct {
	// id is what m.confirm holds while it waits for y.
	id           string
	what         string
	files, trees []string
}

// traceDeletion deletes a trace and the .json beside it.
func (m *dashboard) traceDeletion(t orchestrate.Trace) deletion {
	return deletion{
		id:    "delete:" + folderKey(t) + ":" + t.Repo + "/" + t.File,
		what:  traceTest(t) + "'s trace",
		files: []string{t.Path, strings.TrimSuffix(t.Path, ".zip") + ".json"},
	}
}

// folderDeletion deletes a recording, or every trace in a repo's folder.
func (m *dashboard) folderDeletion(it traceItem) deletion {
	d := deletion{id: "delete:" + it.folder}
	if name, ok := recordingOf(it.folder); ok && m.opts.Root != "" {
		d.what = "the recording " + name + ", its traces and recording.json"
		d.trees = []string{filepath.Join(m.opts.Root, orchestrate.RecordingFolder(name))}
		return d
	}
	d.what = fmt.Sprintf("the %d trace%s in %s/", it.count, plural(it.count), folderName(it.folder))
	for _, t := range m.folderTraces(it.folder) {
		d.files = append(d.files, t.Path, strings.TrimSuffix(t.Path, ".zip")+".json")
	}
	return d
}

// confirmDelete handles the key after d asked to delete: y deletes, any
// other key cancels. It reports whether a deletion was waiting.
func (m *dashboard) confirmDelete(d deletion, key string) (tea.Cmd, bool) {
	if !strings.HasPrefix(m.confirm, "delete:") {
		return nil, false
	}
	waiting := m.confirm
	m.confirm = ""
	if key == "ctrl+c" {
		return tea.Quit, true
	}
	if key != "y" || waiting != d.id {
		m.message = "nothing deleted"
		return nil, true
	}
	var errs []error
	for _, f := range d.files {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	for _, t := range d.trees {
		if err := os.RemoveAll(t); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		m.message = warnStyle.Render("delete failed: " + err.Error())
	} else {
		m.message = "deleted " + d.what
	}
	return m.refresh(), true
}

// askDelete asks to confirm d in the panel.
func (m *dashboard) askDelete(d deletion) {
	m.confirm = d.id
	m.message = "delete " + d.what + "? y deletes it, any other key cancels"
}

// confirmLines are the panel's question while d waits for y, or nil.
func (m *dashboard) confirmLines(d deletion) []string {
	if m.confirm != d.id {
		return nil
	}
	return []string{warnStyle.Render("Delete " + d.what + "?"),
		nameStyle.Render("Press y to delete it") + labelStyle.Render(", any other key to cancel."), ""}
}

// rerunLines are the last lines of a folder's re-run, for its panels.
func (m *dashboard) rerunLines(folder string) []string {
	key := testsAction(folder)
	if m.actions[key] == nil {
		return nil
	}
	text := strings.Split(m.actionText(key), "\n")
	head, tail := text[0], text[1:]
	if len(tail) > traceTail {
		tail = tail[len(tail)-traceTail:]
	}
	return append(append([]string{strings.Replace(head, "neptuno ", "", 1)}, tail...), "")
}
