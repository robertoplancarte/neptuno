package procfile

import (
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	got, err := Parse(strings.NewReader("# comment\nweb: bin/rails server -p 3000\n\nworker:   bundle exec sidekiq\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{"web", "bin/rails server -p 3000"}, {"worker", "bundle exec sidekiq"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %v, want %v", got, want)
	}
	if _, err := Parse(strings.NewReader("no colon here\n")); err == nil {
		t.Error("Parse accepted a line without a name")
	}
}

func TestWrapContainer(t *testing.T) {
	got := WrapContainer([]Entry{{"web", "echo 'hi' && rails s"}}, "/usr/local/bin/neptuno", "api", false)
	want := `exec /usr/local/bin/neptuno container-exec api web 'echo '\''hi'\'' && rails s'`
	if got[0].Command != want {
		t.Errorf("WrapContainer = %s\nwant %s", got[0].Command, want)
	}
	got = WrapContainer([]Entry{{"web", "rails s"}}, "/usr/local/bin/neptuno", "api", true)
	want = `exec /usr/local/bin/neptuno container-exec --wait-for-entrypoint api web 'rails s'`
	if got[0].Command != want {
		t.Errorf("WrapContainer = %s\nwant %s", got[0].Command, want)
	}
}

// TestContainerScriptRecordsItself runs the script with sh, with a scratch
// folder standing in for the container's /dev/shm, and checks that it
// records its PID and start time under its run before the command runs.
func TestContainerScriptRecordsItself(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("neptuno_start reads /proc, as in the container")
	}
	dir := t.TempDir()
	script := strings.ReplaceAll(ContainerScript("api", `cat "$REC"`, false), "/dev/shm/", dir+"/")
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), "NEPTUNO_RUN=r1", "NEPTUNO_PROC=web.ab12", "REC="+dir+"/neptuno-procs/r1/web.ab12")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(out))
	if len(f) != 2 || f[0] != strconv.Itoa(cmd.Process.Pid) || f[1] == "" {
		t.Errorf("record = %q, want the shell's PID %d and a start time", out, cmd.Process.Pid)
	}
	if len(f) == 2 {
		if _, err := strconv.Atoi(f[1]); err != nil {
			t.Errorf("start time %q is not a number", f[1])
		}
	}
}

// TestWrapContainerWaitsForEntrypoint runs the wrapped command's script with
// sh, with a scratch folder standing in for the container's /dev/shm.
func TestWrapContainerWaitsForEntrypoint(t *testing.T) {
	dir := t.TempDir()
	inner := ContainerScript("api", "echo started", true)
	script := strings.ReplaceAll(inner, "/dev/shm/", dir+"/")

	go func() {
		time.Sleep(1500 * time.Millisecond)
		os.WriteFile(dir+"/neptuno-ready", nil, 0o644)
	}()
	out, err := exec.Command("sh", "-c", script).CombinedOutput()
	if err != nil || !strings.HasPrefix(string(out), "Waiting for the api entrypoint.sh") || !strings.HasSuffix(string(out), "started\n") {
		t.Errorf("waiting for setup: %q, %v", out, err)
	}

	if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil || string(out) != "started\n" {
		t.Errorf("setup done: %q, %v", out, err)
	}

	os.Remove(dir + "/neptuno-ready")
	if err := os.WriteFile(dir+"/neptuno-failed", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = exec.Command("sh", "-c", script).CombinedOutput()
	if err == nil || strings.Contains(string(out), "started") || !strings.Contains(string(out), "api entrypoint.sh failed") {
		t.Errorf("setup failed: %q, %v", out, err)
	}

	// The window shows why setup failed.
	if err := os.WriteFile(dir+"/neptuno-setup.log", []byte("PG::DuplicateTable\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _ = exec.Command("sh", "-c", script).CombinedOutput()
	if !strings.Contains(string(out), "PG::DuplicateTable") || !strings.Contains(string(out), "neptuno compose restart api && neptuno restart api") {
		t.Errorf("setup log: %q", out)
	}
}

func TestWrapHost(t *testing.T) {
	got := WrapHost([]Entry{{"web", "npm run dev"}}, "/usr/local/bin/neptuno", "web")
	want := `exec /usr/local/bin/neptuno host-exec web 'npm run dev'`
	if got[0].Command != want {
		t.Errorf("WrapHost = %s\nwant %s", got[0].Command, want)
	}
}

func TestQuoteRoundTripsThroughShell(t *testing.T) {
	for _, s := range []string{"plain", "two words", `it's`, `$HOME "x" \n`, ""} {
		out, err := exec.Command("sh", "-c", "printf %s "+Quote(s)).Output()
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != s {
			t.Errorf("Quote(%q) through sh = %q", s, out)
		}
	}
}
