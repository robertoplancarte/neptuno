package scaffold

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPrepareSharedTests(t *testing.T) {
	const old = "/.neptuno/\n/tests/tmp/\n/tests/node_modules/"
	tests := []struct {
		name, ignore string
		tracked      []string
		adds         bool
		notes        int
	}{
		{name: "older project", ignore: old, adds: true, notes: 1},
		{name: "scaffold committed", ignore: old, tracked: []string{"tests/README.md"}, adds: true, notes: 2},
		{name: "specs committed", ignore: old, tracked: []string{"tests/checkout.spec.ts"}},
		{name: "opted out", ignore: old + "\n!/tests/\n"},
		{name: "ignored already", ignore: "/tests/\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			git := func(args ...string) {
				t.Helper()
				if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			git("init", "-q")
			ignore := filepath.Join(root, ".gitignore")
			if err := os.WriteFile(ignore, []byte(tt.ignore), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, f := range tt.tracked {
				if err := os.MkdirAll(filepath.Join(root, "tests"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, f), []byte("mine\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				git("add", f)
			}

			notes, err := PrepareSharedTests(root)
			if err != nil {
				t.Fatal(err)
			}
			if len(notes) != tt.notes {
				t.Errorf("notes = %q, want %d", notes, tt.notes)
			}
			got := read(t, ignore)
			if added := got != tt.ignore; added != tt.adds || added && !strings.HasSuffix(got, "\n/tests/\n") {
				t.Errorf(".gitignore =\n%s", got)
			}
			if read(t, filepath.Join(root, "tests/support/apps.ts")) != SharedTestsApps {
				t.Error("tests/support/apps.ts was not written")
			}
			// A second run has nothing to do.
			if again, err := PrepareSharedTests(root); err != nil || len(again) != 0 || read(t, ignore) != got {
				t.Errorf("second run: %q, %v", again, err)
			}
		})
	}
}

func TestPrepareSharedTestsOutsideGit(t *testing.T) {
	root := t.TempDir()
	if notes, err := PrepareSharedTests(root); err != nil || len(notes) != 0 {
		t.Errorf("outside git: %q, %v", notes, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".gitignore")); err == nil {
		t.Error("wrote a .gitignore outside git")
	}
}

func TestWriteAgentFilesUpdatesUneditedOnes(t *testing.T) {
	const path = ".claude/skills/neptuno-record-tests/SKILL.md"
	root := t.TempDir()
	if _, err := WriteAgentFiles(root, "acme"); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("---\nname: x\n---\n\n# Old steps in {{.Name}}\n"))
	saved := superseded[path]
	superseded[path] = append(slices.Clone(saved), hex.EncodeToString(sum[:]))
	defer func() { superseded[path] = saved }()

	file := filepath.Join(root, path)
	current := read(t, file)
	for existing, updates := range map[string]bool{
		"---\nname: x\n---\n\n# Old steps in acme\n":                true,
		"---\nname: x\n---\n\n# Old steps in acme\nOur own rule.\n": false,
	} {
		if err := os.WriteFile(file, []byte(existing), 0o644); err != nil {
			t.Fatal(err)
		}
		wrote, err := WriteAgentFiles(root, "acme")
		if err != nil || slices.Contains(wrote, path) != updates {
			t.Errorf("%q: wrote %q, %v; want update %v", existing, wrote, err, updates)
		}
		want := existing
		if updates {
			want = current
		}
		if read(t, file) != want {
			t.Errorf("%q was not handled right", existing)
		}
	}
}

// Today's templates must not count as superseded, or every sync would write
// them again.
func TestSupersededLeavesOutCurrent(t *testing.T) {
	for _, f := range AgentFiles() {
		out, err := render(f.Template, templateData{Name: "acme"})
		if err != nil {
			t.Fatal(err)
		}
		if isSuperseded(f.Path, "acme", out) {
			t.Errorf("%s: superseded lists the current template", f.Path)
		}
	}
}
