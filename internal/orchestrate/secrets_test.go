package orchestrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/project"
)

func TestExplainExitNamesPlaceholder(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "environments", "web")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.local.env.example"), []byte("NPM_TOKEN=\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.local.env"), []byte("NPM_TOKEN=CHANGEME_NPM_TOKEN\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output := "ERR_PNPM_FETCH_404 GET https://npm.pkg.github.com/@acme%2Fui: Not Found - 404\nNo authorization header was set for the request.\n"
	hints := ExplainExit(root, "web", "web", "1", output)
	if len(hints) != 1 || !strings.Contains(hints[0], "NPM_TOKEN in environments/web/secrets.local.env is a placeholder") {
		t.Fatalf("hints = %q", hints)
	}
	if _, err := os.Stat(filepath.Join(root, secretHintsFile("web", "web"))); err != nil {
		t.Errorf("hints not recorded: %v", err)
	}
	o := &Orchestrator{Project: &project.Project{Root: root}}
	warnings := o.secretWarnings(ServiceStatus{Name: "web", Processes: []ProcessStatus{{Name: "web", Status: ProcExited}}})
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "web failed: NPM_TOKEN") {
		t.Errorf("warnings = %q", warnings)
	}

	// A clean exit clears them.
	if hints := ExplainExit(root, "web", "web", "0", output); hints != nil {
		t.Errorf("clean exit: %q", hints)
	}
	if _, err := os.Stat(filepath.Join(root, secretHintsFile("web", "web"))); !os.IsNotExist(err) {
		t.Errorf("hints not cleared: %v", err)
	}
}

func TestDeadPaneCommandNotes(t *testing.T) {
	cmd := DeadPaneCommand("web", "web", "1", "NPM_TOKEN is a placeholder")
	if !strings.Contains(cmd, "echo 'NPM_TOKEN is a placeholder'; echo 'web exited with status 1.") {
		t.Errorf("command: %s", cmd)
	}
}
