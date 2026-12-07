package orchestrate

// Older neptunos ran each repo's processes with an overmind daemon, in a
// tmux server of its own. Neptuno now runs them itself, so it stops those
// daemons when it finds them, as after an upgrade with processes running.

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// legacyFiles reports whether an older neptuno left overmind files for the
// repo.
func (o *Orchestrator) legacyFiles(repo string) bool {
	_, err := os.Stat(o.Project.Path(legacySocket(repo)))
	return err == nil
}

// hostOvermind is an overmind daemon on the host.
type hostOvermind struct {
	PID  int
	Repo string
}

// hostOverminds lists the overmind daemons neptuno started for this
// project, found by their -d <root> and -w <project>-<repo> arguments.
func (o *Orchestrator) hostOverminds() []hostOvermind {
	out, err := o.Runner.Output(o.Project.Root, "ps", "-axo", "pid=,command=")
	if err != nil {
		return nil
	}
	return parseHostOverminds(out, o.Project.Root, o.Project.Name)
}

func parseHostOverminds(ps, root, name string) []hostOvermind {
	var found []hostOvermind
	for _, line := range strings.Split(ps, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || filepath.Base(f[1]) != "overmind" || f[2] != "start" {
			continue
		}
		if !strings.Contains(line+" ", " -d "+root+" ") {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		for i := 3; i < len(f)-1; i++ {
			if f[i] == "-w" && strings.HasPrefix(f[i+1], name+"-") {
				found = append(found, hostOvermind{PID: pid, Repo: strings.TrimPrefix(f[i+1], name+"-")})
				break
			}
		}
	}
	return found
}

// HostWarnings reports the overmind daemons an older neptuno started for
// the project, which ran the repos' processes before neptuno ran them
// itself. It only warns, since they run on the host rather than in a
// disposable container; neptuno up, restart and down stop them.
func (o *Orchestrator) HostWarnings() []string {
	byRepo := map[string][]int{}
	var order []string
	for _, d := range o.hostOverminds() {
		if _, seen := byRepo[d.Repo]; !seen {
			order = append(order, d.Repo)
		}
		byRepo[d.Repo] = append(byRepo[d.Repo], d.PID)
	}
	var out []string
	for _, repo := range order {
		pids := byRepo[repo]
		label := "pid"
		if len(pids) > 1 {
			label = "pids"
		}
		out = append(out, fmt.Sprintf("overmind for %s (%s %s) is left from an older neptuno, which ran processes with it; stop it with: neptuno down %s", repo, label, joinInts(pids), repo))
	}
	return out
}

func joinInts(ns []int) string {
	s := make([]string, len(ns))
	for i, n := range ns {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
}

// stopHostOverminds stops the given overmind daemons with SIGTERM, which
// overmind treats like quit: those still running for a repo after `overmind
// quit`, such as one whose socket a second start replaced.
func (o *Orchestrator) stopHostOverminds(repo string, daemons []hostOvermind) {
	for _, d := range daemons {
		if d.Repo != repo {
			continue
		}
		fmt.Fprintf(o.Log, "Stopping overmind for %s (pid %d)\n", repo, d.PID)
		_ = o.Runner.Check(o.Project.Root, "kill", "-TERM", strconv.Itoa(d.PID))
	}
}

// countFor counts the daemons for repo.
func countFor(daemons []hostOvermind, repo string) int {
	n := 0
	for _, d := range daemons {
		if d.Repo == repo {
			n++
		}
	}
	return n
}

// stopStray stops the repo's overmind daemons that `overmind quit` on its
// socket did not reach, and waits for them to exit, so the next overmind
// doesn't start its processes while theirs still hold the ports.
func (o *Orchestrator) stopStray(repo string, daemons []hostOvermind, quitAnswered bool) {
	n := countFor(daemons, repo)
	if n == 0 || n == 1 && quitAnswered {
		return
	}
	o.stopHostOverminds(repo, daemons)
	deadline := time.Now().Add(5 * time.Second)
	for {
		alive := o.aliveOverminds(repo, daemons)
		if len(alive) == 0 {
			return
		}
		if time.Now().After(deadline) {
			for _, pid := range alive {
				fmt.Fprintf(o.Log, "overmind for %s (pid %d) did not stop; killing it\n", repo, pid)
				_ = o.Runner.Check(o.Project.Root, "kill", "-KILL", strconv.Itoa(pid))
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// aliveOverminds lists the pids of the repo's daemons that still run.
func (o *Orchestrator) aliveOverminds(repo string, daemons []hostOvermind) []int {
	var alive []int
	for _, d := range daemons {
		if d.Repo == repo && o.Runner.Check(o.Project.Root, "kill", "-0", strconv.Itoa(d.PID)) {
			alive = append(alive, d.PID)
		}
	}
	return alive
}

// stopLegacyOvermind stops the overmind daemons an older neptuno started
// for the repo, which ran its processes in a tmux server of their own, so
// they don't hold the ports the repo's processes need, and removes their
// files.
func (o *Orchestrator) stopLegacyOvermind(repo string) {
	p := o.Project
	answered := false
	if _, err := os.Stat(p.Path(legacySocket(repo))); err == nil {
		fmt.Fprintf(o.Log, "Stopping the overmind an older neptuno started for %s\n", repo)
		answered = o.Runner.Check(p.Root, "overmind", "quit", "-s", legacySocket(repo))
	}
	o.stopStray(repo, o.hostOverminds(), answered)
	for _, f := range []string{legacySocket(repo), filepath.Join(".neptuno", "run", repo+".tmux-socket"), filepath.Join(".neptuno", "run", repo+".tmux.conf")} {
		_ = os.Remove(p.Path(f))
	}
}

// legacySocket is the control socket of the overmind an older neptuno
// started for the repo, relative to the project root.
func legacySocket(repo string) string {
	return filepath.Join(".neptuno", "run", repo+".sock")
}
