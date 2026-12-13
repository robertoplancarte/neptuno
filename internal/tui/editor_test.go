package tui

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEditorCommand(t *testing.T) {
	editor := ""
	getenv = func(string) string { return editor }
	t.Cleanup(func() { getenv = os.Getenv })

	for _, c := range []struct {
		env  string
		want []string
	}{
		{"", []string{"vim"}},
		{"  ", []string{"vim"}},
		{"nvim", []string{"nvim"}},
		{"code --wait", []string{"code", "--wait"}},
	} {
		editor = c.env
		if got := editorCommand(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("EDITOR=%q: %q, want %q", c.env, got, c.want)
		}
	}
}

func TestEditor(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "repos", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	getenv = func(string) string { return "nvim" }
	installed := map[string]bool{"nvim": true}
	lookPath = func(name string) (string, error) {
		if installed[name] {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
	t.Cleanup(func() { getenv, lookPath = os.Getenv, defaultLookPath })

	m := newTestDashboard()
	m.opts.Root = root
	api, docs, postgres := m.rows[0], m.rows[1], m.rows[2]

	if note := m.editorNote(api); note != "" {
		t.Errorf("api: %q, want none", note)
	}
	if cmd := m.editor(api); cmd == nil || m.message != "" {
		t.Errorf("editor on api: cmd %v, message %q", cmd != nil, m.message)
	}
	if note := m.editorNote(docs); !strings.Contains(note, "not checked out") {
		t.Errorf("docs: %q", note)
	}
	if cmd := m.editor(postgres); cmd != nil || !strings.Contains(m.message, "container") {
		t.Errorf("editor on postgres: cmd %v, message %q", cmd != nil, m.message)
	}
	installed["nvim"] = false
	if note := m.editorNote(api); !strings.Contains(note, "nvim is not installed") {
		t.Errorf("without nvim: %q", note)
	}
	m.message = ""
	if cmd := key(m, "v"); cmd != nil || !strings.Contains(m.message, "nvim is not installed") {
		t.Errorf("v without nvim: cmd %v, message %q", cmd != nil, m.message)
	}
}
