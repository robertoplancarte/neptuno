package orchestrate

import (
	"strings"

	"github.com/robertoplancarte/neptuno/internal/procfile"
)

// fakeSupervisor records what the orchestrator asks of a Supervisor, and
// pretends the processes it starts run.
type fakeSupervisor struct {
	// calls are "start <repo> <names>", "restart <repo> <names>" and
	// "stop <repo>"; runs holds the run of each start and restart.
	calls []string
	runs  []string
	// procs are each repo's processes; a repo without an entry has no
	// window.
	procs map[string][]Process
	// seq, when set for a repo, is what Processes returns on successive
	// calls instead, the last one repeating.
	seq map[string][][]Process
	// nextPID numbers the processes Start and Restart run.
	nextPID int
}

func newFakeSupervisor() *fakeSupervisor {
	return &fakeSupervisor{procs: map[string][]Process{}, seq: map[string][][]Process{}, nextPID: 500}
}

func names(entries []procfile.Entry) string {
	var n []string
	for _, e := range entries {
		n = append(n, e.Name)
	}
	return strings.Join(n, ",")
}

func (f *fakeSupervisor) run(entries []procfile.Entry) []Process {
	var out []Process
	for _, e := range entries {
		f.nextPID++
		out = append(out, Process{Name: e.Name, PID: f.nextPID, Status: ProcRunning})
	}
	return out
}

func (f *fakeSupervisor) Start(repo, run string, entries []procfile.Entry) error {
	f.calls = append(f.calls, "start "+repo+" "+names(entries))
	f.runs = append(f.runs, run)
	f.procs[repo] = f.run(entries)
	return nil
}

func (f *fakeSupervisor) Processes(repo string) ([]Process, bool) {
	if s := f.seq[repo]; len(s) > 0 {
		out := s[0]
		if len(s) > 1 {
			f.seq[repo] = s[1:]
		}
		return out, true
	}
	list, ok := f.procs[repo]
	return list, ok
}

func (f *fakeSupervisor) Restart(repo, run string, entries []procfile.Entry) error {
	f.calls = append(f.calls, "restart "+repo+" "+names(entries))
	f.runs = append(f.runs, run)
	return nil
}

func (f *fakeSupervisor) Stop(repo string) error {
	f.calls = append(f.calls, "stop "+repo)
	delete(f.procs, repo)
	return nil
}

// fakeSup is the orchestrator's fake supervisor.
func fakeSup(o *Orchestrator) *fakeSupervisor {
	return o.Supervisor.(*fakeSupervisor)
}

// running gives the repo running processes with the given names.
func (f *fakeSupervisor) running(repo string, names ...string) {
	var entries []procfile.Entry
	for _, n := range names {
		entries = append(entries, procfile.Entry{Name: n})
	}
	f.procs[repo] = f.run(entries)
}
