package orchestrate

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The dashboard shows which repos Claude's subagents are working in. The
// Claude it starts reports them through hooks: each hook runs `neptuno
// claude-hook`, which keeps a file per running subagent in
// .neptuno/run/claude. A repo's subagent has the repo's name, which says
// where it works.

// ClaudeHookCommand is the hidden command Claude Code's hooks run.
const ClaudeHookCommand = "claude-hook"

// claudeWork is one running subagent's file.
type claudeWork struct {
	// PID is the Claude Code process the subagent runs in. The file counts
	// only while it lives, so a Claude that is killed leaves nothing behind.
	PID     int       `json:"pid"`
	Session string    `json:"session"`
	Agent   string    `json:"agent"`
	Since   time.Time `json:"since"`
}

// claudeHookInput is the part of a hook's input that ClaudeHook reads.
type claudeHookInput struct {
	Event     string `json:"hook_event_name"`
	Session   string `json:"session_id"`
	AgentID   string `json:"agent_id"`
	AgentType string `json:"agent_type"`
	// BackgroundTasks is nil when the event doesn't list them.
	BackgroundTasks *[]struct {
		ID string `json:"id"`
	} `json:"background_tasks"`
}

func claudeWorkDir(root string) string {
	return filepath.Join(root, ".neptuno", "run", "claude")
}

// ClaudeSettings is the --settings JSON that has Claude Code report its
// subagents to neptuno, for the project at root.
func ClaudeSettings(neptuno, root string) string {
	type hook struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
		Timeout int      `json:"timeout"`
	}
	type matcher struct {
		Hooks []hook `json:"hooks"`
	}
	// With args, Claude Code runs the command itself rather than a shell,
	// so the hook's parent process is Claude.
	run := []matcher{{Hooks: []hook{{Type: "command", Command: neptuno, Args: []string{ClaudeHookCommand, root}, Timeout: 5}}}}
	hooks := map[string][]matcher{}
	for _, event := range []string{"SubagentStart", "SubagentStop", "Stop", "SessionEnd"} {
		hooks[event] = run
	}
	b, _ := json.Marshal(map[string]any{"hooks": hooks})
	return string(b)
}

// ClaudeHook records what a hook's input says about the subagents of the
// Claude Code process pid.
func ClaudeHook(root string, pid int, input io.Reader, now time.Time) error {
	var in claudeHookInput
	if err := json.NewDecoder(input).Decode(&in); err != nil {
		return err
	}
	dir := claudeWorkDir(root)
	switch in.Event {
	case "SubagentStart":
		if !validAgentID(in.AgentID) || in.AgentType == "" {
			return nil
		}
		b, err := json.Marshal(claudeWork{PID: pid, Session: in.Session, Agent: in.AgentType, Since: now})
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		// Renamed into place, so the dashboard never reads half of it.
		path := filepath.Join(dir, in.AgentID+".json")
		if err := os.WriteFile(path+".tmp", b, 0o644); err != nil {
			return err
		}
		return os.Rename(path+".tmp", path)
	case "SubagentStop":
		if validAgentID(in.AgentID) {
			_ = os.Remove(filepath.Join(dir, in.AgentID+".json"))
		}
	case "Stop":
		// A subagent that is stopped rather than finishes has no
		// SubagentStop. When the main turn ends, only the ones in the
		// background still run, and the input lists them.
		if in.BackgroundTasks == nil {
			return nil
		}
		running := map[string]bool{}
		for _, t := range *in.BackgroundTasks {
			running[t.ID] = true
		}
		removeClaudeWork(dir, func(id string, w claudeWork) bool { return w.Session == in.Session && !running[id] })
	case "SessionEnd":
		removeClaudeWork(dir, func(_ string, w claudeWork) bool { return w.Session == in.Session })
	}
	return nil
}

// validAgentID says id can name a file.
func validAgentID(id string) bool {
	return id != "" && !strings.HasPrefix(id, ".") && !strings.ContainsAny(id, `/\`)
}

// removeClaudeWork deletes the files gone picks, by subagent ID, and
// returns the others.
func removeClaudeWork(dir string, gone func(id string, w claudeWork) bool) []claudeWork {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var kept []claudeWork
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		path := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var w claudeWork
		if json.Unmarshal(b, &w) != nil || gone(id, w) {
			_ = os.Remove(path)
			continue
		}
		kept = append(kept, w)
	}
	return kept
}

// readClaudeWork returns when each running subagent started, by its name,
// oldest first, and removes the files of Claudes that are gone.
func readClaudeWork(root string) map[string][]time.Time {
	out := map[string][]time.Time{}
	for _, w := range removeClaudeWork(claudeWorkDir(root), func(_ string, w claudeWork) bool { return !alive(w.PID) }) {
		out[w.Agent] = append(out[w.Agent], w.Since)
	}
	for _, since := range out {
		slices.SortFunc(since, time.Time.Compare)
	}
	return out
}
