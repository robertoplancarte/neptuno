package orchestrate

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/robertoplancarte/neptuno/internal/procfile"
)

func TestChooseMux(t *testing.T) {
	installed := func(names ...string) func(string) error {
		return func(n string) error {
			for _, m := range names {
				if m == n {
					return nil
				}
			}
			return exec.ErrNotFound
		}
	}
	for _, tc := range []struct {
		env       map[string]string
		installed []string
		want      string
	}{
		{nil, []string{"tmux", "rex"}, "tmux"},
		{nil, []string{"rex"}, "rex"},
		{nil, nil, "tmux"},
		{map[string]string{"REX_BLOCK": "b1"}, []string{"tmux", "rex"}, "rex"},
		{map[string]string{"TMUX": "/tmp/x,1,0"}, []string{"tmux", "rex"}, "tmux"},
		{map[string]string{MuxEnv: "rex"}, []string{"tmux"}, "rex"},
		{map[string]string{MuxEnv: "TMUX", "REX_BLOCK": "b1"}, nil, "tmux"},
	} {
		for _, k := range []string{MuxEnv, "REX_BLOCK", "REX_SESSION", "TMUX"} {
			t.Setenv(k, tc.env[k])
		}
		if got := ChooseMux(installed(tc.installed...)); got != tc.want {
			t.Errorf("env %v, installed %v: %s, want %s", tc.env, tc.installed, got, tc.want)
		}
	}
}

func rexSetup(t *testing.T) (*Orchestrator, *fakeRunner) {
	t.Helper()
	o, f := setup(t)
	o.Supervisor = nil
	o.Multiplexer = rexMux{o}
	return o, f
}

func TestRexStart(t *testing.T) {
	o, f := rexSetup(t)
	f.missing = map[string]bool{"claude": true}
	f.nos = map[string]bool{"rex session inspect neptuno-acme": true, "rex window inspect -s neptuno-acme neptuno": true}
	entries := []procfile.Entry{{Name: "web", Command: "bin/web"}, {Name: "worker", Command: "bin/worker"}, {Name: "css", Command: "bin/css"}}
	if err := o.supervisor().Start("api", "r1", entries); err != nil {
		t.Fatal(err)
	}
	root := o.Project.Root
	want := []string{
		"rex new neptuno-acme -c " + root + " --window neptuno -- sh -c /bin/neptuno dashboard",
		"rex window new api -s neptuno-acme -c " + o.Project.Path("repos", "api") + " --focus=false",
		"rex block rename -s neptuno-acme -w api api",
		"rex api call -s neptuno-acme session.new_layer ",
		`rex api call -s neptuno-acme session.set_layer_state {"layer_id":"layer:1","state":"minimized"}`,
	}
	if len(f.cmds) != len(want) {
		t.Fatalf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
	for i, w := range want {
		if !strings.HasPrefix(f.cmds[i], w) || !strings.HasSuffix(w, " ") && f.cmds[i] != w {
			t.Errorf("command %d = %s\nwant %s", i, f.cmds[i], w)
		}
	}

	var params struct {
		Window string    `json:"window_id"`
		Bounds []float64 `json:"bounds"`
		Focus  bool      `json:"focus"`
		Layout any       `json:"layout"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(f.cmds[3], want[3])), &params); err != nil {
		t.Fatal(err)
	}
	if params.Window != "window:api" || params.Focus || len(params.Bounds) != 4 {
		t.Errorf("params = %+v", params)
	}
	proc := func(name, command string) map[string]any {
		var args []any
		for _, a := range []string{"/bin/neptuno", "proc-run", "--root", root, "--repo", "api", "--name", name, "--run", "r1", "--", command} {
			args = append(args, a)
		}
		return map[string]any{"block": map[string]any{
			"flavor":  "com.superlogical.terminal.shell",
			"label":   "api/" + name,
			"options": map[string]any{"command": args, "cwd": root},
		}}
	}
	layout := map[string]any{"split": map[string]any{
		"direction": "horizontal", "ratio": 0.5, "before": proc("web", "bin/web"),
		"after": map[string]any{"split": map[string]any{
			"direction": "vertical", "ratio": 0.5, "before": proc("worker", "bin/worker"), "after": proc("css", "bin/css"),
		}},
	}}
	if !reflect.DeepEqual(params.Layout, layout) {
		got, _ := json.MarshalIndent(params.Layout, "", "  ")
		t.Errorf("layout:\n%s", got)
	}
}

func TestRexStartWithoutLayers(t *testing.T) {
	o, f := rexSetup(t)
	f.rexFails = map[string]bool{"session.new_layer": true}
	var log strings.Builder
	o.Log = &log
	entries := []procfile.Entry{{Name: "web", Command: "bin/web"}, {Name: "css", Command: "bin/css"}}
	if err := o.supervisor().Start("api", "r1", entries); err != nil {
		t.Fatal(err)
	}
	root := o.Project.Root
	proc := func(name, command string) string {
		return "-- /bin/neptuno proc-run --root " + root + " --repo api --name " + name + " --run r1 -- " + command
	}
	got := f.cmds[len(f.cmds)-2:]
	want := []string{
		"rex split -s neptuno-acme -w api --split right --focus=false --label api/web -c " + root + " " + proc("web", "bin/web"),
		"rex split -s neptuno-acme -b api/web --split below --focus=false --label api/css -c " + root + " " + proc("css", "bin/css"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(log.String(), "did not start api's processes minimized") {
		t.Errorf("log: %s", log.String())
	}
}

func TestRexProcLayoutOne(t *testing.T) {
	o, _ := rexSetup(t)
	l := rexSupervisor{rexMux{o}}.procLayout("api", "r1", []procfile.Entry{{Name: "web", Command: "bin/web"}})
	if b, ok := l["block"].(map[string]any); !ok || b["label"] != "api/web" {
		t.Errorf("layout = %v", l)
	}
}

func TestRexDashboardAndClaude(t *testing.T) {
	t.Setenv("REX_BLOCK", "")
	t.Setenv("REX_SESSION", "")
	o, f := rexSetup(t)
	f.nos = map[string]bool{"rex window inspect -s neptuno-acme neptuno": true, "rex block inspect -s neptuno-acme claude": true}
	var log strings.Builder
	o.Log = &log
	if err := o.OpenDashboard(); err != nil {
		t.Fatal(err)
	}
	root := o.Project.Root
	want := []string{
		"rex window new neptuno -s neptuno-acme -c " + root + " --focus=false -- sh -c /bin/neptuno dashboard",
		"rex split -s neptuno-acme -w neptuno --split below --ratio 50 --focus=false --label claude -c " + root + " -- sh -c " + claudeCommand(nil),
		"rex window focus -s neptuno-acme neptuno",
	}
	if !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(log.String(), "Open the neptuno-acme session in Rex") {
		t.Errorf("log: %s", log.String())
	}
}

func TestJSONLabels(t *testing.T) {
	var v any = map[string]any{"windows": []any{
		map[string]any{"id": "w1", "label": "neptuno", "blocks": []any{map[string]any{"label": "claude"}}},
		map[string]any{"id": "w2", "label": "api"},
		map[string]any{"id": "w3"},
	}}
	got := map[string]bool{}
	for _, l := range jsonLabels(v) {
		got[l] = true
	}
	if !got["neptuno"] || !got["api"] || len(got) != 3 {
		t.Errorf("labels = %v", got)
	}
}

// TestRunProc runs `neptuno proc-run` as a Rex block would, and drives it
// through the Rex supervisor: it records the process, runs it again for a
// new run when restarted, leaves a shell when it exits, runs it again from
// that shell, and ends when stopped.
func TestRunProc(t *testing.T) {
	if testing.Short() {
		t.Skip("builds neptuno")
	}
	old := pollInterval
	pollInterval = 20 * time.Millisecond
	t.Cleanup(func() { pollInterval = old })
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "neptuno")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/robertoplancarte/neptuno/cmd/neptuno").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	o, _ := rexSetup(t)
	o.Neptuno = bin
	root := o.Project.Root
	sup := o.supervisor()
	runFile := filepath.Join(tmp, "run")
	web := func(cmd string) procfile.Entry {
		return procfile.Entry{Name: "web", Command: `echo "$NEPTUNO_RUN" > ` + runFile + "; " + cmd}
	}

	cmd := exec.Command(bin, ProcRunCommand, "--root", root, "--repo", "api", "--name", "web", "--run", "r1", "--", web("exec sleep 600").Command)
	stdin, err := cmd.StdinPipe() // the shell left after an exit reads it
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Env = append(os.Environ(), "SHELL=/bin/sh")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); stdin.Close() })

	state := func(what string, ok func(Process) bool) Process {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			list, _ := sup.Processes("api")
			if len(list) == 1 && ok(list[0]) {
				return list[0]
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: processes %+v\noutput:\n%s", what, list, out.String())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	readRun := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			b, _ := os.ReadFile(runFile)
			if strings.TrimSpace(string(b)) == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("NEPTUNO_RUN = %q, want %s", b, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	first := state("web runs", func(p Process) bool { return p.Status == ProcRunning && p.PID > 0 })
	readRun("r1")

	if err := sup.Restart("api", "r2", []procfile.Entry{web("exec sleep 600")}); err != nil {
		t.Fatal(err)
	}
	state("web runs again", func(p Process) bool { return p.Status == ProcRunning && p.PID > 0 && p.PID != first.PID })
	readRun("r2")

	if err := sup.Restart("api", "r3", []procfile.Entry{web("echo boom; exit 3")}); err != nil {
		t.Fatal(err)
	}
	state("web exits to a shell", func(p Process) bool { return p.Status == ProcExited })
	readRun("r3")
	if !strings.Contains(out.String(), "web exited with status 3. Run it again with: neptuno restart api:web") {
		t.Errorf("output:\n%s", out.String())
	}

	if err := sup.Restart("api", "r4", []procfile.Entry{web("exec sleep 600")}); err != nil {
		t.Fatal(err)
	}
	state("web runs from the shell", func(p Process) bool { return p.Status == ProcRunning && p.PID > 0 })
	readRun("r4")

	if err := sup.Stop("api"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("proc-run did not end when stopped")
	}
	if list, ok := sup.Processes("api"); ok {
		t.Errorf("after stop: %+v", list)
	}
}

func TestRexRestartAddsToLayer(t *testing.T) {
	o, f := rexSetup(t)
	root := o.Project.Root
	if err := os.MkdirAll(procDir(root, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeProcState(ProcRunOptions{Root: root, Repo: "api", Name: "web"}, ProcState{Name: "web", Wrapper: os.Getpid(), Status: ProcExited}); err != nil {
		t.Fatal(err)
	}
	entries := []procfile.Entry{{Name: "web", Command: "bin/web"}, {Name: "css", Command: "bin/css"}}
	if err := o.supervisor().Restart("api", "r2", entries); err != nil {
		t.Fatal(err)
	}
	want := "rex split -s neptuno-acme -b api/web --split below --focus=false --label api/css -c " + root +
		" -- /bin/neptuno proc-run --root " + root + " --repo api --name css --run r2 -- bin/css"
	if len(f.cmds) == 0 || f.cmds[len(f.cmds)-1] != want {
		t.Errorf("commands:\n%s\nwant last:\n%s", strings.Join(f.cmds, "\n"), want)
	}
}
