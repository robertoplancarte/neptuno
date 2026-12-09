package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestNewProjectReachesS3ByItsBrowserName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acme")
	if _, err := Init(Options{Name: "acme", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	compose := read(t, filepath.Join(dir, "compose.yml"))
	var cf struct {
		Services map[string]struct {
			Networks any `yaml:"networks"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(compose), &cf); err != nil {
		t.Fatal(err)
	}
	if !hasS3Alias(cf.Services["proxy"].Networks) {
		t.Errorf("proxy lacks the s3.localhost alias:\n%s", compose)
	}
	env := read(t, filepath.Join(dir, "environments", "_shared", "base.env"))
	if !strings.Contains(env, "\nS3_ENDPOINT=http://s3.localhost\n") || strings.Contains(env, "s3:8333") {
		t.Errorf("base.env:\n%s", env)
	}
	if S3UpgradeNeeded(dir) {
		t.Error("a new project should not need the s3 upgrade")
	}
	if log, err := UpgradeS3(dir); err != nil || len(log) != 0 {
		t.Errorf("UpgradeS3 on a new project = %v, %v", log, err)
	}
}

// oldCompose is compose.yml as init wrote it before s3.localhost, with
// four-space indentation and a comment after the proxy.
const oldCompose = `name: acme

services:
    proxy:
        image: caddy:2
        ports: ["80:80"]
        volumes:
            - ./Caddyfile:/etc/caddy/Caddyfile:ro
            - caddy:/data

    # Object storage.
    s3:
        image: chrislusf/seaweedfs
        command: server -s3 -dir=/data
        ports: ["8333:8333"]
        volumes: ["s3:/data"]
    shop:
        build: dockerfiles/shop
volumes:
    caddy:
    s3:
`

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, content := range files {
		path := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUpgradeS3MovesAnOldProject(t *testing.T) {
	root := t.TempDir()
	entry := "#!/bin/sh\nsetup() { :; }\n" + oldS3EntrypointBlock + "\nexec \"$@\"\n"
	writeTree(t, root, map[string]string{
		"compose.yml":                          oldCompose,
		"environments/_shared/base.env":        "PGHOST=postgres\nS3_ENDPOINT=http://s3:8333\n",
		"environments/shop/base.env":           "# From the storage_s3 option\nexport AWS_ENDPOINT=\"http://s3:8333/\"\nS3_BUCKET=shop-development\n",
		"environments/shop/dev.local.env":      "AWS_ENDPOINT=http://s3:8333\n",
		"environments/api/base.env":            "API_S3=http://s3:8333/other\n",
		"dockerfiles/shop/entrypoint.sh":       entry,
		"dockerfiles/edited/entrypoint.sh":     "status=$(curl -s -o /dev/null -w '%{http_code}' -X PUT \"$AWS_ENDPOINT/$S3_BUCKET\") # mine\n",
		"dockerfiles/plain/entrypoint.sh":      "#!/bin/sh\nexec \"$@\"\n",
		"environments/_shared/base.env.backup": "S3_ENDPOINT=http://s3:8333\n",
	})
	if !S3UpgradeNeeded(root) {
		t.Fatal("an old project should need the s3 upgrade")
	}
	log, err := UpgradeS3(root)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(log, "\n")
	for _, want := range []string{
		"added   compose.yml proxy network alias s3.localhost",
		"updated environments/_shared/base.env: http://s3:8333 is now http://s3.localhost",
		"updated environments/shop/base.env: http://s3:8333 is now http://s3.localhost",
		"updated dockerfiles/shop/entrypoint.sh: the bucket setup reaches s3.localhost",
		"note    environments/shop/dev.local.env sets http://s3:8333; change it to http://s3.localhost",
		"note    dockerfiles/edited/entrypoint.sh creates its bucket with curl",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "plain") || strings.Contains(got, "api/base.env") || strings.Contains(got, ".backup") {
		t.Errorf("log names files it should leave alone:\n%s", got)
	}

	wantCompose := strings.Replace(oldCompose, "            - caddy:/data\n", `            - caddy:/data
        # Containers reach S3 through the proxy by the same name browsers use, so
        # presigned URLs signed for s3.localhost work in both places.
        networks:
            default:
                aliases: [s3.localhost]
`, 1)
	if c := read(t, filepath.Join(root, "compose.yml")); c != wantCompose {
		t.Errorf("compose.yml:\n%s\nwant:\n%s", c, wantCompose)
	}
	for path, want := range map[string]string{
		"environments/_shared/base.env":   "PGHOST=postgres\nS3_ENDPOINT=http://s3.localhost\n",
		"environments/shop/base.env":      "# From the storage_s3 option\nexport AWS_ENDPOINT=\"http://s3.localhost\"\nS3_BUCKET=shop-development\n",
		"environments/shop/dev.local.env": "AWS_ENDPOINT=http://s3:8333\n",
		"environments/api/base.env":       "API_S3=http://s3:8333/other\n",
		"dockerfiles/shop/entrypoint.sh":  "#!/bin/sh\nsetup() { :; }\n" + S3EntrypointBlock + "\nexec \"$@\"\n",
	} {
		if got := read(t, filepath.Join(root, path)); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", path, got, want)
		}
	}

	if S3UpgradeNeeded(root) {
		t.Error("the project still needs the upgrade after it")
	}
	log, err = UpgradeS3(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range log {
		if !strings.HasPrefix(l, "note ") {
			t.Errorf("a second run changed something: %s", l)
		}
	}
}

func TestUpgradeS3LeavesOtherProjectsAlone(t *testing.T) {
	t.Run("no s3", func(t *testing.T) {
		root := t.TempDir()
		writeTree(t, root, map[string]string{
			"compose.yml":                   "services:\n  proxy:\n    image: caddy:2\n",
			"environments/_shared/base.env": "S3_ENDPOINT=http://s3:8333\n",
		})
		if log, err := UpgradeS3(root); err != nil || len(log) != 0 || S3UpgradeNeeded(root) {
			t.Errorf("UpgradeS3 = %v, %v", log, err)
		}
	})
	t.Run("proxy with networks of its own", func(t *testing.T) {
		root := t.TempDir()
		compose := "services:\n  proxy:\n    image: caddy:2\n    networks: [front]\n  s3:\n    image: chrislusf/seaweedfs\nnetworks:\n  front:\n"
		writeTree(t, root, map[string]string{"compose.yml": compose})
		log, err := UpgradeS3(root)
		if err != nil || len(log) != 1 || !strings.Contains(log[0], "add s3.localhost to its default network's aliases by hand") {
			t.Errorf("UpgradeS3 = %v, %v", log, err)
		}
		if read(t, filepath.Join(root, "compose.yml")) != compose {
			t.Error("compose.yml changed")
		}
	})
	t.Run("no compose.yml", func(t *testing.T) {
		if log, err := UpgradeS3(t.TempDir()); err != nil || len(log) != 0 {
			t.Errorf("UpgradeS3 = %v, %v", log, err)
		}
	})
}
