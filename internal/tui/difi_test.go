package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDifi(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "repos", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	found := true
	lookPath = func(string) (string, error) {
		if found {
			return "/usr/bin/difi", nil
		}
		return "", errors.New("not found")
	}
	t.Cleanup(func() { lookPath = defaultLookPath })

	m := newTestDashboard()
	m.opts.Root = root
	api, docs, postgres := m.rows[0], m.rows[1], m.rows[2]

	if note := m.difiNote(api); note != "" {
		t.Errorf("api: %q, want none", note)
	}
	if cmd := m.difi(api); cmd == nil || m.message != "" {
		t.Errorf("difi on api: cmd %v, message %q", cmd != nil, m.message)
	}
	if note := m.difiNote(docs); !strings.Contains(note, "not checked out") {
		t.Errorf("docs: %q", note)
	}
	if note := m.difiNote(postgres); !strings.Contains(note, "container") {
		t.Errorf("postgres: %q", note)
	}
	if cmd := m.difi(postgres); cmd != nil || !strings.Contains(m.message, "container") {
		t.Errorf("difi on postgres: cmd %v, message %q", cmd != nil, m.message)
	}
	found = false
	if text := m.difiText(api); !strings.Contains(text, "brew install difi") {
		t.Errorf("without difi:\n%s", text)
	}
}
