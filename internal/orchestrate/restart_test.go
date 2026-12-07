package orchestrate

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robertoplancarte/neptuno/internal/project"
)

// restartSetup makes api a Rails app behind http://api.localhost, with web
// and worker running.
func restartSetup(t *testing.T) (*Orchestrator, *fakeRunner, *strings.Builder) {
	t.Helper()
	old := pollInterval
	pollInterval = time.Millisecond
	t.Cleanup(func() { pollInterval = old })
	o, f := setup(t)
	root := o.Project.Root
	for path, content := range map[string]string{
		"Caddyfile":                       "http://api.localhost {\n\treverse_proxy api:3000\n}\n",
		"repos/api/config/application.rb": "",
		"repos/api/bin/rails":             "",
		".neptuno/procfiles/api/Procfile": "web: x\nworker: y\n",
	} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fakeSup(o).running("api", "web", "worker")
	if err := o.setRun("api", "r1"); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	o.Log = &log
	return o, f, &log
}

// plist builds a process list from name, pid and status triples, such as
// plist("web", 100, ProcRunning).
func plist(fields ...any) []Process {
	var out []Process
	for i := 0; i+2 < len(fields); i += 3 {
		out = append(out, Process{Name: fields[i].(string), PID: fields[i+1].(int), Status: fields[i+2].(string)})
	}
	return out
}

var (
	statusBefore = plist("web", 100, ProcRunning, "worker", 101, ProcRunning)
	statusAfter  = plist("web", 200, ProcRunning, "worker", 201, ProcRunning)
)

// probes answers the health checks with codes in turn, repeating the last,
// and records the URLs.
func probes(o *Orchestrator, codes ...int) *[]string {
	var urls []string
	o.healthProbe = func(_ context.Context, url string) (int, error) {
		urls = append(urls, url)
		code := codes[0]
		if len(codes) > 1 {
			codes = codes[1:]
		}
		if code == 0 {
			return 0, errors.New("connection refused")
		}
		return code, nil
	}
	return &urls
}

func TestRestartWaitsForNewProcessesAndHealth(t *testing.T) {
	o, _, log := restartSetup(t)
	// The old pids still show right after the restart, then web is between
	// processes, then both run again.
	fakeSup(o).seq["api"] = [][]Process{statusBefore, statusBefore, statusBefore, plist("web", 0, ProcDead, "worker", 201, ProcRunning), statusAfter}
	urls := probes(o, 0, 502, 200)

	if err := o.Restart("api", "", RestartOptions{Wait: time.Second}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(fakeSup(o).calls, "restart api web,worker") {
		t.Errorf("supervisor calls: %q", fakeSup(o).calls)
	}
	if len(*urls) != 3 || (*urls)[0] != "http://api.localhost/up" {
		t.Errorf("probed %q, want http://api.localhost/up three times", *urls)
	}
	if !strings.Contains(log.String(), "Waiting for api to answer at http://api.localhost/up") ||
		!strings.Contains(log.String(), "api is up: http://api.localhost/up answered 200") {
		t.Errorf("log:\n%s", log)
	}
}

func TestRestartOneProcessWaitsOnlyForIt(t *testing.T) {
	o, _, _ := restartSetup(t)
	// worker keeps its pid: only web is restarted.
	fakeSup(o).seq["api"] = [][]Process{statusBefore, statusBefore, plist("web", 200, ProcRunning, "worker", 101, ProcRunning)}
	probes(o, 200)
	if err := o.Restart("api", "web", RestartOptions{Wait: time.Second}); err != nil {
		t.Fatal(err)
	}
}

func TestRestartTimesOut(t *testing.T) {
	o, _, _ := restartSetup(t)
	fakeSup(o).seq["api"] = [][]Process{statusBefore, statusBefore, statusAfter}
	probes(o, 502)
	err := o.Restart("api", "", RestartOptions{Wait: 30 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "api did not answer at http://api.localhost/up") ||
		!strings.Contains(err.Error(), "last: 502 Bad Gateway") {
		t.Errorf("err = %v", err)
	}

	// A process that never comes back.
	fakeSup(o).seq["api"] = [][]Process{statusBefore}
	err = o.Restart("api", "", RestartOptions{Wait: 30 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "web, worker did not start again") {
		t.Errorf("err = %v", err)
	}
}

func TestRestartFailsWhenAProcessDiesWhileBooting(t *testing.T) {
	o, _, _ := restartSetup(t)
	fakeSup(o).seq["api"] = [][]Process{statusBefore, statusBefore, statusAfter, statusAfter, plist("web", 0, ProcExited, "worker", 201, ProcRunning)}
	probes(o, 502)
	err := o.Restart("api", "", RestartOptions{Wait: time.Minute})
	if err == nil || !strings.Contains(err.Error(), "web exited while api was starting") {
		t.Errorf("err = %v", err)
	}
}

func TestRestartHealthConfig(t *testing.T) {
	o, _, log := restartSetup(t)
	fakeSup(o).seq["api"] = [][]Process{statusBefore, statusBefore, statusAfter}

	o.Project.Config.Repos["api"] = project.RepoConfig{Health: "off"}
	urls := probes(o, 200)
	if err := o.Restart("api", "", RestartOptions{Wait: time.Second}); err != nil {
		t.Fatal(err)
	}
	if len(*urls) != 0 {
		t.Errorf("probed %q with health: off", *urls)
	}

	o.Project.Config.Repos["api"] = project.RepoConfig{Health: "healthz"}
	fakeSup(o).seq["api"] = [][]Process{statusBefore, statusBefore, statusAfter}
	urls = probes(o, 404)
	if err := o.Restart("api", "", RestartOptions{Wait: time.Second}); err != nil {
		t.Fatal(err)
	}
	if len(*urls) != 1 || (*urls)[0] != "http://api.localhost/healthz" {
		t.Errorf("probed %q", *urls)
	}
	if !strings.Contains(log.String(), "warning: api answers at http://api.localhost/healthz, but with 404 Not Found") {
		t.Errorf("log:\n%s", log)
	}

	// No wait: no probe.
	urls = probes(o, 200)
	if err := o.Restart("api", "", RestartOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(*urls) != 0 {
		t.Errorf("probed %q without waiting", *urls)
	}
}

func TestHealthURLDefaults(t *testing.T) {
	o, _, _ := restartSetup(t)
	if url, _ := o.healthURL("api"); url != "http://api.localhost/up" {
		t.Errorf("rails: %q", url)
	}
	if err := os.Remove(o.Project.Path("repos", "api", "bin", "rails")); err != nil {
		t.Fatal(err)
	}
	if url, _ := o.healthURL("api"); url != "http://api.localhost/" {
		t.Errorf("other: %q", url)
	}
	if url, why := o.healthURL("web"); url != "" || !strings.Contains(why, "no site") {
		t.Errorf("no site: %q, %q", url, why)
	}
}

// TestRestartStopsLegacyOverminds checks that the overmind daemons an
// older neptuno left running for a repo are stopped, and every process
// started again in their place.
func TestRestartStopsLegacyOverminds(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f, log := restartSetup(t)
	root := o.Project.Root
	f.ps = "  11 overmind start -d " + root + " -s .neptuno/run/api.sock -w acme-api\n" +
		"  12 overmind start -d " + root + " -s .neptuno/run/api.sock -w acme-api\n"
	f.alive = map[int]bool{11: true, 12: true}
	probes(o, 200)

	if err := o.Restart("api", "web", RestartOptions{Wait: time.Second}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.cmds, "\n"); !strings.Contains(got, "kill -TERM 11\nkill -TERM 12") {
		t.Errorf("commands:\n%s", got)
	}
	if want := []string{"stop api", "start api web,worker"}; !reflect.DeepEqual(fakeSup(o).calls, want) {
		t.Errorf("supervisor calls = %q, want %q", fakeSup(o).calls, want)
	}
	for _, s := range []string{"Restarting all of api's processes, not only web", "api is up"} {
		if !strings.Contains(log.String(), s) {
			t.Errorf("log lacks %q:\n%s", s, log)
		}
	}
}

func TestProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/up" {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	o := &Orchestrator{}
	// *.localhost goes to this machine.
	url := strings.Replace(srv.URL, "127.0.0.1", "api.localhost", 1)
	if code, err := o.probe(context.Background(), url+"/up"); err != nil || code != http.StatusFound {
		t.Errorf("/up: %d, %v; want the redirect itself", code, err)
	}
	if code, _ := o.probe(context.Background(), url+"/"); code != http.StatusServiceUnavailable {
		t.Errorf("/: %d", code)
	}
	srv.Close()
	if _, err := o.probe(context.Background(), url+"/up"); err == nil || strings.Contains(err.Error(), "Get ") {
		t.Errorf("closed: %v, want the bare dial error", err)
	}
}
