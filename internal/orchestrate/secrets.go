package orchestrate

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/robertoplancarte/neptuno/internal/secrets"
	"github.com/robertoplancarte/neptuno/internal/state"
)

// secretHintsFile records which placeholder secrets may explain a repo's
// process's last exit, relative to the project root. It holds key names
// and file paths only.
func secretHintsFile(repo, process string) string {
	return filepath.Join(".neptuno", "run", repo+".exits", process+".secrets.json")
}

// ExplainExit points a process that exited with a non-zero status at the
// repo's placeholder secrets its last output suggests, such as NPM_TOKEN
// after pnpm's "No authorization header was set". It records the lines
// for `neptuno status` and returns them, or clears what an earlier exit
// recorded when there are none.
func ExplainExit(root, repo, process, status, output string) []string {
	if root == "" || repo == "" || process == "" {
		return nil
	}
	path := filepath.Join(root, secretHintsFile(repo, process))
	var hints []string
	if status != "0" && status != "" {
		st, _ := state.Load(root)
		related := secrets.Related(secrets.RepoPlaceholders(root, repo, st.PlaceholderSecrets), output)
		hints = secrets.Hints(repo, related)
	}
	if len(hints) == 0 {
		_ = os.Remove(path)
		return nil
	}
	if b, err := json.Marshal(hints); err == nil && os.MkdirAll(filepath.Dir(path), 0o755) == nil {
		_ = os.WriteFile(path, b, 0o644)
	}
	return hints
}

// secretWarnings are the hints ExplainExit recorded for the repo's
// stopped processes.
func (o *Orchestrator) secretWarnings(s ServiceStatus) []string {
	var out []string
	for _, proc := range s.Processes {
		if proc.Status == ProcRunning {
			continue
		}
		b, err := os.ReadFile(o.Project.Path(secretHintsFile(s.Name, proc.Name)))
		if err != nil {
			continue
		}
		var hints []string
		if json.Unmarshal(b, &hints) != nil {
			continue
		}
		for _, h := range hints {
			out = append(out, proc.Name+" failed: "+h)
		}
	}
	return out
}

// secretExamples are the *.local.env.example files for what plan starts.
func (o *Orchestrator) secretExamples(names []string) []*secrets.Example {
	examples, err := secrets.FindExamples(o.Project.Root, names, o.Project.IsRepo)
	if err != nil {
		o.logf("warning: could not read the *.local.env.example files: %v\n", err)
		return nil
	}
	return examples
}

// fillSecrets writes placeholders for the keys missing from the started
// repos' and services' *.local.env files, without asking: the CLI asks in
// a terminal first and sets UpOptions.SecretsChecked.
func (o *Orchestrator) fillSecrets(names []string, set map[string]string) error {
	examples := o.secretExamples(names)
	if len(examples) == 0 {
		return nil
	}
	_, err := secrets.Fill(secrets.FillOptions{Root: o.Project.Root, Examples: examples, Set: set, Out: o.logWriter()})
	return err
}

// remindSecrets prints a line for each started repo's file that still
// holds placeholders.
func (o *Orchestrator) remindSecrets(names []string) {
	examples := o.secretExamples(names)
	if len(examples) == 0 {
		return
	}
	st, err := state.Load(o.Project.Root)
	if err != nil {
		return
	}
	lines := secrets.Reminders(o.Project.Root, examples, st.PlaceholderSecrets)
	for _, l := range lines {
		o.logf("%s\n", l)
	}
	if len(lines) > 0 {
		o.logf("Fill them in with `neptuno secrets`, or edit the files.\n")
	}
}

func (o *Orchestrator) logWriter() io.Writer {
	if o.Log == nil {
		return io.Discard
	}
	return o.Log
}

func (o *Orchestrator) logf(format string, args ...any) {
	fmt.Fprintf(o.logWriter(), format, args...)
}
