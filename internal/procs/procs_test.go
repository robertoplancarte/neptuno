package procs

import (
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/robertoplancarte/neptuno/internal/procfile"
)

// fakeDocker writes a docker stand-in that runs `docker compose exec`
// locally the way the container would: in a new session, with the -e
// variables set and a scratch folder standing in for /dev/shm.
func fakeDocker(t *testing.T) (docker, shm string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the scripts read /proc")
	}
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid not installed")
	}
	dir := t.TempDir()
	shm = filepath.Join(dir, "shm")
	docker = filepath.Join(dir, "docker")
	script := `#!/bin/sh
shift 2
if [ "$1" = -T ]; then
	shift
	# FAKE_WATCH_DIES makes the first watchdog exit at once.
	if [ -n "$FAKE_WATCH_DIES" ] && [ ! -e "$FAKE_WATCH_DIES" ]; then : > "$FAKE_WATCH_DIES"; exit 1; fi
fi
while [ "$1" = -e ]; do export "$2"; shift 2; done
shift
script=$(printf '%s' "$3" | sed "s#/dev/shm/#` + shm + `/#g")
exec setsid -w sh -c "$script"
`
	if err := os.WriteFile(docker, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return docker, shm
}

// records lists the files under the scratch neptuno-procs folder.
func records(shm string) []string {
	files, _ := filepath.Glob(filepath.Join(shm, "neptuno-procs", "*", "*"))
	return files
}

// alive reports whether the process group a record names still exists.
func alive(t *testing.T, record string) bool {
	t.Helper()
	b, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.Fields(string(b))[0])
	return groupAlive(pid)
}

// groupAlive reports whether the process group led by pid has a member
// that is not a zombie: one whose parent has yet to reap it has stopped.
func groupAlive(pid int) bool {
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, f := range stats {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		s := string(b)
		fields := strings.Fields(s[strings.LastIndex(s, ")")+1:])
		if len(fields) > 2 && fields[2] == strconv.Itoa(pid) && fields[0] != "Z" {
			return true
		}
	}
	return false
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func execAsync(opts ExecOptions) (chan int, chan os.Signal) {
	sigs := make(chan os.Signal, 1)
	opts.Signals = sigs
	done := make(chan int, 1)
	go func() { done <- Exec(opts) }()
	return done, sigs
}

func TestExecForwardsInterrupt(t *testing.T) {
	docker, shm := fakeDocker(t)
	done, sigs := execAsync(ExecOptions{
		Docker: docker, Service: "api", Process: "web", Run: "r1",
		Script: procfile.ContainerScript("api", `trap 'exit 0' INT; while :; do sleep 0.1; done`, false),
	})
	waitFor(t, "the record", func() bool { return len(records(shm)) == 1 })
	rec := records(shm)[0]
	if !strings.HasPrefix(filepath.Base(rec), "web.") || filepath.Base(filepath.Dir(rec)) != "r1" {
		t.Errorf("record = %s, want r1/web.<id>", rec)
	}
	sigs <- syscall.SIGINT
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("exit code %d, want 0 from the trap", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Exec did not return after SIGINT")
	}
	if len(records(shm)) != 0 {
		t.Errorf("records left: %v", records(shm))
	}
}

// TestExecStopsGroupOnHangup is a Procfile line whose terminal goes away:
// the command, which ignores SIGINT, and its children are stopped.
func TestExecStopsGroupOnHangup(t *testing.T) {
	docker, shm := fakeDocker(t)
	done, sigs := execAsync(ExecOptions{
		Docker: docker, Service: "api", Process: "web", Run: "r1",
		Script: procfile.ContainerScript("api", `trap '' INT; sleep 1000 & while :; do sleep 0.1; done`, false),
	})
	waitFor(t, "the record", func() bool { return len(records(shm)) == 1 })
	b, err := os.ReadFile(records(shm)[0])
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.Fields(string(b))[0])
	sigs <- syscall.SIGHUP
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("Exec did not return after SIGHUP")
	}
	if groupAlive(pid) {
		t.Error("the command's process group survived")
	}
}

// TestExecStopsGroupWithoutWatchdog loses the watchdog first, and checks
// that a hangup still stops the command, through a fresh one.
func TestExecStopsGroupWithoutWatchdog(t *testing.T) {
	docker, shm := fakeDocker(t)
	t.Setenv("FAKE_WATCH_DIES", filepath.Join(t.TempDir(), "died"))
	done, sigs := execAsync(ExecOptions{
		Docker: docker, Service: "api", Process: "web", Run: "r1",
		Script: procfile.ContainerScript("api", `trap '' INT; while :; do sleep 0.1; done`, false),
	})
	waitFor(t, "the record", func() bool { return len(records(shm)) == 1 })
	b, err := os.ReadFile(records(shm)[0])
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.Fields(string(b))[0])
	time.Sleep(200 * time.Millisecond) // let Exec see the watchdog exit
	sigs <- syscall.SIGHUP
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("Exec did not return after SIGHUP")
	}
	if groupAlive(pid) {
		t.Error("the command's process group survived")
	}
}

func TestExecPassesExitStatus(t *testing.T) {
	docker, shm := fakeDocker(t)
	code := Exec(ExecOptions{
		Docker: docker, Service: "api", Process: "web", Run: "r1",
		Script: procfile.ContainerScript("api", "exit 3", false),
	})
	if code != 3 {
		t.Errorf("exit code %d, want 3", code)
	}
	waitFor(t, "the record to go", func() bool { return len(records(shm)) == 0 })
}

// TestSweep starts processes under two runs and an unrecorded one, and
// checks that the sweep stops only those of the other run.
// TestExecRunsComposeInDir checks that every compose command Exec starts
// runs in Dir, the project's root, and not in the current directory, where
// a repo's own compose file would shadow the project's.
func TestExecRunsComposeInDir(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	docker := filepath.Join(bin, "docker")
	log := filepath.Join(bin, "dirs")
	script := "#!/bin/sh\npwd -P >> " + log + "\nshift 2\nif [ \"$1\" = -T ]; then cat >/dev/null; fi\nexit 0\n"
	if err := os.WriteFile(docker, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	code := Exec(ExecOptions{
		Docker: docker, Dir: dir, Service: "api", Process: "web", Run: "r1",
		Script: "true", Stdout: io.Discard, Stderr: io.Discard,
		Signals: make(chan os.Signal), WatchdogTimeout: 5 * time.Second,
	})
	if code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(b))
	if len(lines) < 2 {
		t.Fatalf("compose ran %d times, want the command and its watchdog: %q", len(lines), b)
	}
	for _, got := range lines {
		if got != want {
			t.Errorf("compose ran in %s, want %s", got, want)
		}
	}
}

func TestSweep(t *testing.T) {
	docker, shm := fakeDocker(t)
	start := func(run, proc, command string) *exec.Cmd {
		cmd := exec.Command(docker, "compose", "exec", "-e", RunEnv+"="+run, "-e", ProcEnv+"="+proc, "api", "sh", "-c",
			procfile.ContainerScript("api", command, false))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		return cmd
	}
	start("old", "web.a1", "trap '' TERM; while :; do sleep 0.1; done")
	start("old", "worker.b2", "sleep 1000")
	start("current", "web.c3", "sleep 1000")
	waitFor(t, "the records", func() bool { return len(records(shm)) == 3 })

	// A record whose PID now belongs to another process: never touched.
	stranger := exec.Command("setsid", "sleep", "1000")
	if err := stranger.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stranger.Process.Kill(); _ = stranger.Wait() })
	if err := os.MkdirAll(filepath.Join(shm, "neptuno-procs", "older"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(shm, "neptuno-procs", "older", "reused.d4"), []byte(strconv.Itoa(stranger.Process.Pid)+" 1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(shm, "neptuno-procs", "older", "init.e5"), []byte("1 1\n"), 0o644)

	script := strings.ReplaceAll(SweepScript, "/dev/shm/", shm+"/")
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), RunEnv+"=current")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ParseSweep(string(out)), ","); got != "web,worker" {
		t.Errorf("swept %q, want web,worker", got)
	}
	left := records(shm)
	if len(left) != 1 || !strings.Contains(left[0], "/current/web.c3") {
		t.Errorf("records left: %v", left)
	}
	if !alive(t, left[0]) {
		t.Error("the current run's process was stopped")
	}
	if syscall.Kill(stranger.Process.Pid, 0) != nil {
		t.Error("the process with a reused PID was stopped")
	}
}

// TestProbeFindsPortHolder listens on a port in this process and checks
// that the probe names it, and that it reports a PID that is not running.
func TestProbeFindsPortHolder(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the probe reads /proc")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port

	probe := func(env ...string) Holder {
		cmd := exec.Command("sh", "-c", ProbeScript)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		h, _ := ParseProbe(string(out))
		return h
	}
	if h := probe("NEPTUNO_PORT=" + strconv.Itoa(port)); h.PID != os.Getpid() || h.Cmd == "" || h.Run != "" {
		t.Errorf("port holder = %+v, want this test, pid %d, unrecorded", h, os.Getpid())
	}
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	if h := probe("NEPTUNO_PID=" + strconv.Itoa(gone.Process.Pid)); !h.Gone || h.PID != gone.Process.Pid {
		t.Errorf("exited pid = %+v, want gone", h)
	}
	l.Close()
	if h, ok := ParseProbe(""); ok {
		t.Errorf("empty probe = %+v, want nothing", h)
	}
}

// TestAliveIgnoresZombies checks that a process group whose only member
// has exited, but whose parent has not reaped it, counts as stopped, as in
// a container whose PID 1 doesn't reap.
func TestAliveIgnoresZombies(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("neptuno_alive reads /proc, as in the container")
	}
	cmd := exec.Command("sh", "-c", "read _")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	check := func() bool {
		return exec.Command("sh", "-c", aliveFunc+"neptuno_alive "+pid).Run() == nil
	}
	if !check() {
		t.Fatal("a running group is not alive")
	}
	in.Close() // it exits; not waiting for it leaves a zombie
	waitFor(t, "the zombie", func() bool {
		b, _ := os.ReadFile("/proc/" + pid + "/stat")
		s := string(b)
		return len(s) > 0 && strings.Fields(s[strings.LastIndex(s, ")")+1:])[0] == "Z"
	})
	if check() {
		t.Error("a group of zombies is alive")
	}
	_ = cmd.Wait()
}
