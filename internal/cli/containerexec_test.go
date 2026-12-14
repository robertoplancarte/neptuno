package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// TestComposeDirIgnoresRepoComposeFile is a repo that ships its own
// docker-compose.yml: container-exec, started in the repo's folder, must
// still run compose in the project's root.
func TestComposeDirIgnoresRepoComposeFile(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repos", "lists-service")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(root, "compose.yml"):        "services:\n  lists-service:\n    image: alpine\n",
		filepath.Join(repo, "docker-compose.yml"): "services:\n  laas:\n    image: alpine\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, wd := range []string{repo, filepath.Join(root, "repos"), root} {
		if got := composeDir(wd); got != root {
			t.Errorf("composeDir(%s) = %s, want %s", wd, got, root)
		}
	}
	outside := t.TempDir()
	if got := composeDir(outside); got != outside {
		t.Errorf("composeDir(%s) = %s, want it unchanged outside a project", outside, got)
	}
}
