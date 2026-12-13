package orchestrate

import (
	"reflect"
	"strings"
	"testing"
)

func TestClaudeOpensTheDashboardWithClaudeArgs(t *testing.T) {
	t.Setenv("TMUX", "")
	o, f := setup(t)

	if err := o.Claude(ClaudeOptions{Args: []string{"--continue"}}); err != nil {
		t.Fatal(err)
	}
	root := o.Project.Root
	want := []string{
		"tmux new-session -d -s neptuno-acme -n neptuno -c " + root + " /bin/neptuno dashboard -- --continue",
		"tmux select-window -t =neptuno-acme:neptuno",
		"attach: tmux attach-session -t =neptuno-acme",
	}
	if !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
}

func TestClaudeSelectsTheOpenDashboard(t *testing.T) {
	t.Setenv("TMUX", "/tmp/tmux-0/default,1,0")
	o, f := setup(t)
	f.sessions, f.windows[DashboardWindow] = true, true
	var log strings.Builder
	o.Log = &log

	if err := o.Claude(ClaudeOptions{Args: []string{"--continue"}, Detach: true}); err != nil {
		t.Fatal(err)
	}
	want := []string{"tmux select-window -t =neptuno-acme:neptuno"}
	if !reflect.DeepEqual(f.cmds, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(f.cmds, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(log.String(), "arguments for claude were not used") {
		t.Errorf("log: %s", log.String())
	}
}

func TestClaudeNeedsClaude(t *testing.T) {
	o, f := setup(t)
	f.missing = map[string]bool{"claude": true}
	if err := o.Claude(ClaudeOptions{}); err == nil || !strings.Contains(err.Error(), "claude not found") {
		t.Errorf("err = %v", err)
	}
}
