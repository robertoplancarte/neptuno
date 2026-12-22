package orchestrate

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestClaudeHookTracksSubagents(t *testing.T) {
	root := t.TempDir()
	start := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	hook := func(pid int, minute int, format string, args ...any) {
		t.Helper()
		in := strings.NewReader(fmt.Sprintf(format, args...))
		if err := ClaudeHook(root, pid, in, start.Add(time.Duration(minute)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	begin := func(pid, minute int, session, id, agent string) {
		t.Helper()
		hook(pid, minute, `{"hook_event_name":"SubagentStart","session_id":%q,"agent_id":%q,"agent_type":%q}`, session, id, agent)
	}
	expect := func(when string, want map[string]int) {
		t.Helper()
		got := readClaudeWork(root)
		if len(got) != len(want) {
			t.Fatalf("%s: %v, want %v", when, got, want)
		}
		for repo, n := range want {
			if len(got[repo]) != n {
				t.Errorf("%s: %s has %d, want %d", when, repo, len(got[repo]), n)
			}
		}
	}
	me := os.Getpid()

	expect("before anything runs", nil)
	begin(me, 2, "s1", "a1", "api")
	begin(me, 1, "s1", "a2", "api")
	begin(me, 3, "s1", "w1", "web")
	begin(me, 3, "s2", "d1", "docs")
	expect("all started", map[string]int{"api": 2, "web": 1, "docs": 1})
	if since := readClaudeWork(root)["api"]; !since[0].Equal(start.Add(time.Minute)) {
		t.Errorf("api's subagents are not oldest first: %v", since)
	}

	hook(me, 4, `{"hook_event_name":"SubagentStop","session_id":"s1","agent_id":"a1","agent_type":"api","background_tasks":[]}`)
	expect("one finished", map[string]int{"api": 1, "web": 1, "docs": 1})

	// w1 was stopped, which has no SubagentStop; s2 is another session.
	hook(me, 5, `{"hook_event_name":"Stop","session_id":"s1"}`)
	expect("a Stop that lists no tasks", map[string]int{"api": 1, "web": 1, "docs": 1})
	hook(me, 5, `{"hook_event_name":"Stop","session_id":"s1","background_tasks":[{"id":"a2","type":"subagent"}]}`)
	expect("the turn ended", map[string]int{"api": 1, "docs": 1})

	hook(me, 6, `{"hook_event_name":"SessionEnd","session_id":"s1"}`)
	expect("the session ended", map[string]int{"docs": 1})

	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	begin(gone.Process.Pid, 7, "s3", "x1", "web")
	expect("a Claude that was killed", map[string]int{"docs": 1})

	begin(me, 8, "s1", "../../escape", "api")
	expect("an ID that is a path", map[string]int{"docs": 1})
}

func TestClaudeSettings(t *testing.T) {
	var s struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type, Command string
				Args          []string
			}
		}
	}
	if err := json.Unmarshal([]byte(ClaudeSettings("/opt/my bin/neptuno", "/p/acme")), &s); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"SubagentStart", "SubagentStop", "Stop", "SessionEnd"} {
		if len(s.Hooks[event]) != 1 || len(s.Hooks[event][0].Hooks) != 1 {
			t.Fatalf("%s hooks: %+v", event, s.Hooks[event])
		}
		h := s.Hooks[event][0].Hooks[0]
		if h.Type != "command" || h.Command != "/opt/my bin/neptuno" || strings.Join(h.Args, " ") != "claude-hook /p/acme" {
			t.Errorf("%s hook: %+v", event, h)
		}
	}
}
