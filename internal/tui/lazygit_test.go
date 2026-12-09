package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLazygit(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "repos", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	found := true
	lookPath = func(string) (string, error) {
		if found {
			return "/usr/bin/lazygit", nil
		}
		return "", errors.New("not found")
	}
	t.Cleanup(func() { lookPath = defaultLookPath })

	m := newTestDashboard()
	m.opts.Root = root
	api, docs, postgres := m.rows[0], m.rows[1], m.rows[2]

	if note := m.lazygitNote(api); note != "" {
		t.Errorf("api: %q, want none", note)
	}
	if cmd := m.lazygit(api); cmd == nil || m.message != "" {
		t.Errorf("lazygit on api: cmd %v, message %q", cmd != nil, m.message)
	}
	if note := m.lazygitNote(docs); !strings.Contains(note, "not checked out") {
		t.Errorf("docs: %q", note)
	}
	if note := m.lazygitNote(postgres); !strings.Contains(note, "container") {
		t.Errorf("postgres: %q", note)
	}
	if cmd := m.lazygit(postgres); cmd != nil || !strings.Contains(m.message, "container") {
		t.Errorf("lazygit on postgres: cmd %v, message %q", cmd != nil, m.message)
	}
	found = false
	if text := m.lazygitText(api); !strings.Contains(text, "brew install lazygit") {
		t.Errorf("without lazygit:\n%s", text)
	}
}
