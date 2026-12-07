package orchestrate

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robertoplancarte/neptuno/internal/mcp"
	"github.com/robertoplancarte/neptuno/internal/procfile"
	"github.com/robertoplancarte/neptuno/internal/proxy"
)

// RestartOptions configures Restart.
type RestartOptions struct {
	// Wait is how long Restart waits for the restarted processes to run
	// again and the repo's app to answer its health check. Zero returns as
	// soon as the processes have been started again.
	Wait time.Duration
}

// DefaultRestartWait is how long `neptuno restart` waits for the app.
const DefaultRestartWait = 90 * time.Second

// pollInterval is how often Restart looks at the processes and the app
// while it waits.
var pollInterval = 500 * time.Millisecond

// Restart restarts a repo's processes, or one of them, in their panes. A
// process whose pane was closed gets a new one, and a repo whose window was
// closed starts again. With opts.Wait it then waits for the processes to
// run again and for the app to answer its health check, so a test run right
// after it doesn't meet the proxy's 502s.
func (o *Orchestrator) Restart(repo, process string, opts RestartOptions) error {
	p := o.Project
	if !p.IsRepo(repo) {
		return fmt.Errorf("unknown repo %q", repo)
	}
	sup := o.supervisor()
	_, running := sup.Processes(repo)
	run := o.currentRun(repo)
	legacy := countFor(o.hostOverminds(), repo) > 0 || o.legacyFiles(repo)
	if !running && run == "" && !legacy {
		return fmt.Errorf("%s is not running; start it with `neptuno up %s`", repo, repo)
	}
	if ok, err := o.writeProcfile(repo); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("%s has no Procfile processes to restart", repo)
	}
	entries, err := procfile.ParseFile(o.generatedProcfile(repo))
	if err != nil {
		return err
	}
	if process != "" {
		i := slices.IndexFunc(entries, func(e procfile.Entry) bool { return e.Name == process })
		if i < 0 {
			var names []string
			for _, e := range entries {
				names = append(names, e.Name)
			}
			return fmt.Errorf("%s has no %q process; its Procfile has %s", repo, process, strings.Join(names, ", "))
		}
	}

	var before map[string]processState
	if !running || run == "" || legacy {
		// Its window was closed, or an older neptuno's overmind runs it:
		// start everything again.
		if process != "" {
			fmt.Fprintf(o.Log, "Restarting all of %s's processes, not only %s\n", repo, process)
			process = ""
		}
		if err := o.openWindow(repo, true); err != nil {
			return err
		}
	} else {
		if process != "" {
			entries = slices.DeleteFunc(entries, func(e procfile.Entry) bool { return e.Name != process })
		}
		o.sweep(repo, run)
		before = o.processStates(repo)
		fmt.Fprintf(o.Log, "Restarting %s\n", restartLabel(repo, process))
		if err := sup.Restart(repo, run, entries); err != nil {
			return err
		}
	}
	if opts.Wait <= 0 {
		return nil
	}
	return o.waitUp(repo, process, before, opts.Wait)
}

func restartLabel(repo, process string) string {
	if process == "" {
		return repo + "'s processes"
	}
	return repo + ":" + process
}

// processState is one of a repo's processes, as Restart waits on it.
type processState struct {
	PID    int
	Status string
}

// processStates reads the repo's processes, by name. It is empty when the
// repo has no window.
func (o *Orchestrator) processStates(repo string) map[string]processState {
	list, ok := o.supervisor().Processes(repo)
	if !ok {
		return nil
	}
	states := map[string]processState{}
	for _, p := range list {
		states[p.Name] = processState{PID: p.PID, Status: p.Status}
	}
	return states
}

// waitUp waits for the restarted processes to run again, then for the
// repo's app to answer its health check. before holds the processes as
// they were before the restart, or is nil after a fresh start.
func (o *Orchestrator) waitUp(repo, process string, before map[string]processState, wait time.Duration) error {
	start := time.Now()
	deadline := start.Add(wait)

	// The processes being restarted that were running: each one stops and
	// starts again with a new pid. One that had already exited
	// is not waited for; the health check tells whether the app is up.
	targets := map[string]int{}
	if before == nil {
		for name := range o.processStates(repo) {
			targets[name] = -1
		}
	} else {
		for name, st := range before {
			if (process == "" || name == process) && st.PID > 0 && st.Status == ProcRunning {
				targets[name] = st.PID
			}
		}
	}
	for len(targets) > 0 {
		states := o.processStates(repo)
		for name, old := range targets {
			st, ok := states[name]
			if !ok {
				delete(targets, name)
				continue
			}
			if st.PID > 0 && st.PID != old && st.Status == ProcRunning {
				delete(targets, name)
			}
		}
		if len(targets) == 0 {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not start again within %s; its window in %s shows why", strings.Join(sortedKeys(targets), ", "), wait, o.SessionName())
		}
		time.Sleep(pollInterval)
	}

	url, why := o.healthURL(repo)
	if url == "" {
		if why != "" {
			fmt.Fprintf(o.Log, "%s's processes are running; %s\n", repo, why)
		}
		return nil
	}
	fmt.Fprintf(o.Log, "Waiting for %s to answer at %s\n", repo, url)
	last := ""
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		code, err := o.probe(ctx, url)
		cancel()
		switch {
		case err != nil:
			last = err.Error()
		case code == http.StatusBadGateway || code == http.StatusServiceUnavailable || code == http.StatusGatewayTimeout:
			last = fmt.Sprintf("%d %s", code, http.StatusText(code))
		default:
			took := time.Since(start).Round(100 * time.Millisecond)
			if code >= 400 {
				fmt.Fprintf(o.Log, "warning: %s answers at %s, but with %d %s (after %s)\n", repo, url, code, http.StatusText(code), took)
			} else {
				fmt.Fprintf(o.Log, "%s is up: %s answered %d after %s\n", repo, url, code, took)
			}
			return nil
		}
		// A process that exits while the app boots won't answer.
		if dead := o.deadProcesses(repo, process); len(dead) > 0 {
			return fmt.Errorf("%s exited while %s was starting; its window in %s shows why", strings.Join(dead, ", "), repo, o.SessionName())
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not answer at %s within %s (last: %s); its window in %s shows why", repo, url, wait, last, o.SessionName())
		}
		time.Sleep(pollInterval)
	}
}

// deadProcesses lists the restarted processes that exited again.
func (o *Orchestrator) deadProcesses(repo, process string) []string {
	var dead []string
	for name, st := range o.processStates(repo) {
		if st.Status != ProcRunning && (process == "" || name == process) {
			dead = append(dead, name)
		}
	}
	slices.Sort(dead)
	return dead
}

// healthURL is where the repo's app answers its health check, through the
// reverse proxy, or "" with why when there is none to check.
func (o *Orchestrator) healthURL(repo string) (url, why string) {
	p := o.Project
	check := strings.TrimSpace(p.Config.Repos[repo].Health)
	switch strings.ToLower(check) {
	case "off", "false", "none", "no":
		return "", ""
	}
	if strings.HasPrefix(check, "http://") || strings.HasPrefix(check, "https://") {
		return check, ""
	}
	if check == "" {
		check = "/"
		if isRails(p.Path("repos", repo)) {
			check = "/up"
		}
	}
	if !strings.HasPrefix(check, "/") {
		check = "/" + check
	}
	containers := o.composeContainers()
	sites, published := o.proxySites(containers)
	var base string
	for _, l := range proxy.URLs(sites, repo, published) {
		if !l.Pattern {
			base = strings.TrimSuffix(l.URL, "/")
			break
		}
	}
	if base == "" {
		return "", "the Caddyfile has no site for it, so there is no URL to check"
	}
	if _, ok := p.Services[proxyService]; ok && containers[proxyService].State != "running" {
		return "", "the proxy is not running, so its URL can't be checked"
	}
	return base + check, ""
}

// isRails reports whether dir holds a Rails app, which answers /up once it
// has booted.
func isRails(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "config", "application.rb"))
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, "bin", "rails"))
	return err == nil
}

// healthClient sends the health checks: *.localhost goes to this machine,
// redirects are not followed, and Caddy's local certificates are accepted.
var healthClient = func() *http.Client {
	c := mcp.HTTPClient()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	c.Transport.(*http.Transport).DisableKeepAlives = true
	return c
}()

// probe sends a GET to url and returns the status code. Tests replace it.
func (o *Orchestrator) probe(ctx context.Context, url string) (int, error) {
	if o.healthProbe != nil {
		return o.healthProbe(ctx, url)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := healthClient.Do(req)
	if err != nil {
		// Drop the "Get <url>:" the client wraps the error in.
		var uerr *neturl.Error
		if errors.As(err, &uerr) {
			return 0, uerr.Err
		}
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	return resp.StatusCode, nil
}

func sortedKeys(m map[string]int) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
