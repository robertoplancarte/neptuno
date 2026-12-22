package scaffold

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInitCreatesLayout(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acme")
	if _, err := Init(Options{Name: "acme", Dir: dir, Services: ServiceNames()}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	for _, folder := range Folders {
		info, err := os.Stat(filepath.Join(dir, folder))
		if err != nil || !info.IsDir() {
			t.Errorf("folder %s missing", folder)
		}
	}
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(dir, f.path)); err != nil {
			t.Errorf("file %s missing: %v", f.path, err)
		}
	}

	compose := read(t, filepath.Join(dir, "compose.yml"))
	for _, want := range []string{
		"name: acme\n",
		"image: caddy:2",
		"image: postgres:18",
		"postgres:/var/lib/postgresql\"]",
		"image: hook0/hook0-api:1.0.2",
		"DATABASE_URL: postgres://postgres:postgres@postgres:5432/postgres",
		"image: hook0/hook0-output-worker:1.0.7",
		"condition: service_completed_successfully",
		"SMTP_CONNECTION_URL: smtp://mailpit:1025",
		"API_ENDPOINT: http://hook0.localhost/api/v1",
		"image: axllent/mailpit:v1",
		"image: valkey/valkey:8",
		"image: chrislusf/seaweedfs",
		"./Caddyfile:/etc/caddy/Caddyfile:ro",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("compose.yml missing %q", want)
		}
	}

	caddy := read(t, filepath.Join(dir, "Caddyfile"))
	if !strings.Contains(caddy, "http://s3.localhost {\n\treverse_proxy s3:8333\n}") {
		t.Errorf("Caddyfile missing s3 site block:\n%s", caddy)
	}
	if !strings.Contains(caddy, "http://hook0.localhost {\n\treverse_proxy /api/* hook0:8081\n\treverse_proxy hook0-dashboard:80\n}") {
		t.Errorf("Caddyfile missing hook0 site block:\n%s", caddy)
	}
	env := read(t, filepath.Join(dir, "environments", "_shared", "base.env"))
	for _, want := range []string{"HOOK0_API_URL=http://hook0:8081/api/v1", "HOOK0_API_TOKEN=", "HOOK0_APPLICATION_ID=", "SMTP_HOST=mailpit"} {
		if !strings.Contains(env, want) {
			t.Errorf("base.env missing %q:\n%s", want, env)
		}
	}

	gitignore := read(t, filepath.Join(dir, ".gitignore"))
	for _, want := range []string{"/.neptuno/", "*.local.env", "compose.override.yml", "neptuno.local.yml"} {
		if !strings.Contains(gitignore, want) {
			t.Errorf(".gitignore missing %q", want)
		}
	}
}

func TestInitDefaultsDirToName(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := Init(Options{Name: "acme"}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if _, err := os.Stat("acme/compose.yml"); err != nil {
		t.Fatalf("compose.yml not created under ./acme: %v", err)
	}
}

func TestInitAllowsEmptyExistingDir(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(Options{Name: "acme", Dir: dir}); err != nil {
		t.Fatalf("Init into empty dir: %v", err)
	}
}

func TestInitRefusesNonEmptyDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(Options{Name: "acme", Dir: dir}); err == nil {
		t.Fatal("Init into non-empty dir succeeded, want error")
	}
	if got := read(t, filepath.Join(dir, "compose.yml")); got != "mine" {
		t.Fatalf("existing compose.yml was overwritten: %q", got)
	}
}

func TestValidateName(t *testing.T) {
	for _, name := range []string{"acme", "acme-dev", "acme_dev", "1password"} {
		if err := ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", name, err)
		}
	}
	for _, name := range []string{"", "Acme", "-acme", "_acme", "acme dev", "../acme", "acme/dev"} {
		if err := ValidateName(name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateName(%q) = %v, want ErrInvalidName", name, err)
		}
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWriteAgentFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wrote, err := WriteAgentFiles(root, "acme")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"AGENTS.md",
		".claude/settings.json",
		".claude/commands/record.md",
		".claude/skills/neptuno-add-repo/SKILL.md",
		".claude/skills/neptuno-debug-service/SKILL.md",
		".claude/skills/neptuno-delegate-to-repo/SKILL.md",
		".claude/skills/neptuno-partial-start/SKILL.md",
		".claude/skills/neptuno-record-tests/SKILL.md",
		".claude/skills/neptuno-system-tests/SKILL.md",
	}
	if strings.Join(wrote, ",") != strings.Join(want, ",") {
		t.Errorf("wrote %q, want %q", wrote, want)
	}
	if got := read(t, filepath.Join(root, "CLAUDE.md")); got != "mine\n" {
		t.Errorf("overwrote CLAUDE.md: %q", got)
	}
	if got := read(t, filepath.Join(root, "AGENTS.md")); !strings.HasPrefix(got, "# acme\n") || !strings.Contains(got, "neptuno exec <repo> -- <command>") {
		t.Errorf("AGENTS.md =\n%s", got)
	}
	var settings struct {
		Permissions struct{ Allow, Deny []string }
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(root, ".claude/settings.json"))), &settings); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(settings.Permissions.Allow, "Edit(/repos/**)") || !slices.Contains(settings.Permissions.Allow, "Bash(neptuno exec *)") {
		t.Errorf("settings.json allows %q", settings.Permissions.Allow)
	}
	if !slices.Contains(settings.Permissions.Allow, "Edit(/tests/**)") || !slices.Contains(settings.Permissions.Allow, "Bash(neptuno record *)") {
		t.Errorf("settings.json doesn't allow writing and recording tests: %q", settings.Permissions.Allow)
	}
	if cmd := read(t, filepath.Join(root, ".claude/commands/record.md")); !strings.HasPrefix(cmd, "---\ndescription: ") || !strings.Contains(cmd, "neptuno-record-tests") || !strings.Contains(cmd, "$ARGUMENTS") {
		t.Errorf("record.md doesn't hand $ARGUMENTS to the record skill:\n%s", cmd)
	}
	for _, path := range want[3:] {
		skill := read(t, filepath.Join(root, path))
		name := filepath.Base(filepath.Dir(path))
		if !strings.HasPrefix(skill, "---\nname: "+name+"\ndescription: ") || strings.Contains(skill, "{{") {
			t.Errorf("%s has no frontmatter naming it, or an unrendered template:\n%s", path, skill)
		}
	}
	if again, err := WriteAgentFiles(root, "acme"); err != nil || len(again) != 0 {
		t.Errorf("second run wrote %q, %v", again, err)
	}
}

func TestInitWritesAgentFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acme")
	if _, err := Init(Options{Name: "acme", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "CLAUDE.md")); got != "@AGENTS.md\n" {
		t.Errorf("CLAUDE.md = %q", got)
	}
	for _, f := range AgentFiles() {
		if _, err := os.Stat(filepath.Join(dir, f.Path)); err != nil {
			t.Errorf("%s missing: %v", f.Path, err)
		}
	}
}
