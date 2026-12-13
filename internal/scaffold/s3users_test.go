package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestS3UsersNewProject(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acme")
	if _, err := Init(Options{Name: "acme", Dir: dir, Services: []string{"s3"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, S3ConfigPath)); string(got) != S3Config {
		t.Errorf("%s = %q", S3ConfigPath, got)
	}
	if S3UsersNeeded(dir) {
		t.Error("a new project needs the users upgrade")
	}
}

func TestUpgradeS3Users(t *testing.T) {
	dir := t.TempDir()
	old := "services:\n  proxy:\n    image: caddy:2\n  s3:\n    image: chrislusf/seaweedfs\n    command: server -s3 -dir=/data\n    ports: [\"8333:8333\"]\n    volumes: [\"s3:/data\"]\nvolumes:\n  s3:\n"
	if err := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if !S3UsersNeeded(dir) {
		t.Fatal("old project doesn't need the upgrade")
	}
	log, err := UpgradeS3Users(dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(log, "\n") != "created seaweedfs/s3.json\nupdated compose.yml service s3: reads its users from seaweedfs/s3.json" {
		t.Errorf("log:\n%s", strings.Join(log, "\n"))
	}
	b, _ := os.ReadFile(filepath.Join(dir, "compose.yml"))
	var cf struct {
		Services map[string]struct {
			Command string   `yaml:"command"`
			Volumes []string `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(b, &cf); err != nil {
		t.Fatal(err)
	}
	s3 := cf.Services["s3"]
	if s3.Command != "server -s3 -s3.config=/etc/seaweedfs/s3.json -dir=/data" || strings.Join(s3.Volumes, ",") != "s3:/data,./seaweedfs/s3.json:/etc/seaweedfs/s3.json:ro" {
		t.Errorf("s3 = %+v", s3)
	}
	if !strings.Contains(string(b), "  proxy:\n    image: caddy:2\n") {
		t.Errorf("rest of compose.yml changed:\n%s", b)
	}
	if S3UsersNeeded(dir) {
		t.Error("still needed after the upgrade")
	}
	if log, _ := UpgradeS3Users(dir); len(log) != 0 {
		t.Errorf("second run: %v", log)
	}

	// Lost file: written again.
	os.Remove(filepath.Join(dir, S3ConfigPath))
	if log, _ := UpgradeS3Users(dir); strings.Join(log, ",") != "created seaweedfs/s3.json" {
		t.Errorf("after removing the file: %v", log)
	}
}

func TestUpgradeS3UsersCustomCommand(t *testing.T) {
	dir := t.TempDir()
	custom := "services:\n  s3:\n    image: chrislusf/seaweedfs\n    command: server -s3 -dir=/data -volume.max=0\n"
	if err := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	log, err := UpgradeS3Users(dir)
	if err != nil || len(log) != 1 || !strings.HasPrefix(log[0], "note ") {
		t.Errorf("log %v, %v; want one note", log, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "compose.yml")); string(b) != custom {
		t.Error("changed a compose.yml with a command of its own")
	}
	if _, err := os.Stat(filepath.Join(dir, S3ConfigPath)); err == nil {
		t.Error("wrote the users file for a command of its own")
	}

	// Users of its own are left alone, without a note.
	own := "services:\n  s3:\n    command: server -s3 -s3.config=/mine.json -dir=/data\n"
	os.WriteFile(filepath.Join(dir, "compose.yml"), []byte(own), 0o644)
	if log, _ := UpgradeS3Users(dir); len(log) != 0 || S3UsersNeeded(dir) {
		t.Errorf("own users: %v", log)
	}
}
