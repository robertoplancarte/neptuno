package cli

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/scaffold"

	"github.com/robertoplancarte/neptuno/internal/tui"
)

func TestInitCommand(t *testing.T) {
	t.Chdir(t.TempDir())

	var out bytes.Buffer
	root := NewRootCommand()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"init", "acme", "--no-git"})
	if err := root.Execute(); err != nil {
		t.Fatalf("init: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Created acme/") {
		t.Errorf("unexpected output:\n%s", out.String())
	}
	if _, err := os.Stat("acme/compose.yml"); err != nil {
		t.Errorf("compose.yml not created: %v", err)
	}
	if _, err := os.Stat("acme/.git"); err == nil {
		t.Errorf("--no-git still created a git repository")
	}
}

func TestInitCommandRejectsBadName(t *testing.T) {
	t.Chdir(t.TempDir())

	root := NewRootCommand()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"init", "Acme"})
	if err := root.Execute(); err == nil {
		t.Fatal("init Acme succeeded, want error")
	}
	if _, err := os.Stat("Acme"); err == nil {
		t.Error("directory created for invalid name")
	}
}

func runInit(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	root := NewRootCommand()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"init"}, args...))
	err := root.Execute()
	return out.String(), err
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInitServicesFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	out, err := runInit(t, "acme", "--no-git", "--services", "hook0")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Adding postgres, mailpit too") || !strings.Contains(out, "with proxy, postgres, mailpit, hook0") {
		t.Errorf("output doesn't explain the services:\n%s", out)
	}
	compose := readFile(t, "acme/compose.yml")
	for _, want := range []string{"image: caddy:2", "image: postgres:18", "image: hook0/hook0-api:1.0.2", "image: hook0/hook0-output-worker:1.0.7", "image: hook0/hook0-frontend:1.2.1", "image: axllent/mailpit:v1", "  hook0-setup:\n"} {
		if !strings.Contains(compose, want) {
			t.Errorf("compose.yml missing %q", want)
		}
	}
	if strings.Contains(compose, "valkey") || strings.Contains(compose, "seaweedfs") || strings.Contains(readFile(t, "acme/Caddyfile"), "s3.localhost") ||
		strings.Contains(readFile(t, "acme/environments/_shared/base.env"), "S3_ENDPOINT") {
		t.Error("s3 was set up without being chosen")
	}
}

func TestInitNoServices(t *testing.T) {
	t.Chdir(t.TempDir())
	if out, err := runInit(t, "acme", "--no-git", "--services="); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	compose := readFile(t, "acme/compose.yml")
	if !strings.Contains(compose, "proxy:") || strings.Contains(compose, "postgres") {
		t.Errorf("compose.yml =\n%s", compose)
	}
}

func TestInitRejectsUnknownService(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := runInit(t, "acme", "--no-git", "--services", "mysql"); err == nil || !strings.Contains(err.Error(), "mysql") {
		t.Fatalf("err = %v, want unknown service mysql", err)
	}
	if _, err := os.Stat("acme"); err == nil {
		t.Error("directory created for an unknown service")
	}
}

func TestInitAddsServicesToExistingProject(t *testing.T) {
	t.Chdir(t.TempDir())
	if out, err := runInit(t, "acme", "--no-git", "--services", "postgres"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	// The user's own edits must survive.
	compose := readFile(t, "acme/compose.yml") + "\n# my note\n"
	if err := os.WriteFile("acme/compose.yml", []byte(compose), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := runInit(t, "acme"); err == nil || !strings.Contains(err.Error(), "--services") {
		t.Fatalf("non-interactive init in a project = %v, want a hint about --services", err)
	}

	out, err := runInit(t, "acme", "--services", "postgres,valkey,s3,hook0")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	for _, want := range []string{"kept    compose.yml service postgres", "added   compose.yml service hook0", "added   Caddyfile site http://hook0.localhost", "added   Caddyfile site http://s3.localhost"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	got := readFile(t, "acme/compose.yml")
	if !strings.HasPrefix(got, strings.TrimRight(compose, "\n")[:strings.Index(compose, "volumes:")]) {
		t.Errorf("existing services changed:\n%s", got)
	}
	for _, want := range []string{"# my note", "image: valkey/valkey:8", "image: chrislusf/seaweedfs", "image: hook0/hook0-api:1.0.2", "  s3:\n", "  valkey:\n", "  hook0-worker:\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("compose.yml missing %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "postgres:\n    image") != 1 {
		t.Errorf("postgres duplicated:\n%s", got)
	}
	env := readFile(t, "acme/environments/_shared/base.env")
	if strings.Count(env, "DATABASE_HOST=") != 1 || !strings.Contains(env, "REDIS_URL=") || !strings.Contains(env, "HOOK0_API_TOKEN=") {
		t.Errorf("base.env =\n%s", env)
	}

	// From inside the project, with no name, and everything there already.
	t.Chdir("acme")
	out, err = runInit(t, "--services", "hook0")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if strings.Contains(out, "added") {
		t.Errorf("second run added something:\n%s", out)
	}
}

func TestInitMenu(t *testing.T) {
	t.Chdir(t.TempDir())
	var offered [][]string
	pickServices = func(opts tui.ChecklistOptions) ([]string, error) {
		offered = append(offered, opts.Names)
		if len(offered) == 1 {
			if strings.Join(opts.Preselected, ",") != "postgres,valkey,s3,s3-manager,mailpit,hook0" {
				t.Errorf("new project preselects %v, want every default but the opt-in playwright", opts.Preselected)
			}
			if !slices.Contains(opts.Names, "playwright") {
				t.Errorf("new project menu %v does not offer playwright", opts.Names)
			}
			return []string{"postgres"}, nil
		}
		if deps, _ := opts.Closure([]string{"hook0"}); strings.Join(deps, ",") != "mailpit,hook0" {
			t.Errorf("closure = %v, want mailpit,hook0 (postgres is there)", deps)
		}
		return []string{"hook0"}, nil
	}
	t.Cleanup(func() { pickServices = tui.PickChecklist })

	root, _ := os.Getwd()
	if _, err := createAndAdd(t, root); err != nil {
		t.Fatal(err)
	}
	if strings.Join(offered[1], ",") != "valkey,s3,s3-manager,mailpit,hook0,playwright" {
		t.Errorf("second menu offered %v, want the missing services", offered[1])
	}
	if got := readFile(t, "acme/compose.yml"); !strings.Contains(got, "hook0:") || strings.Contains(got, "seaweedfs") {
		t.Errorf("compose.yml =\n%s", got)
	}
}

// createAndAdd runs the interactive paths directly, since tests have no
// terminal.
func createAndAdd(t *testing.T, dir string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := newInitCommand()
	cmd.SetOut(&out)
	if err := createProject(cmd, "acme", nil, true, true); err != nil {
		return out.String(), err
	}
	err := addServices(cmd, dir+"/acme", nil, true)
	return out.String(), err
}

func TestInitMovesAnOldProjectToS3Localhost(t *testing.T) {
	t.Chdir(t.TempDir())
	if out, err := runInit(t, "acme", "--no-git", "--services", "s3"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	// Make it look like a project from before s3.localhost.
	compose := readFile(t, "acme/compose.yml")
	aliases := "    # Containers reach S3" + strings.SplitN(scaffold.ProxyAliases, "# Containers reach S3", 2)[1]
	aliases = strings.ReplaceAll(strings.TrimSuffix(aliases, "\n"), "\n", "\n    ") + "\n"
	old := strings.Replace(compose, aliases, "", 1)
	if old == compose {
		t.Fatalf("no alias block in compose.yml:\n%s", compose)
	}
	env := strings.Replace(readFile(t, "acme/environments/_shared/base.env"), "S3_ENDPOINT=http://s3.localhost", "S3_ENDPOINT=http://s3:8333", 1)
	if err := os.WriteFile("acme/compose.yml", []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("acme/environments/_shared/base.env", []byte(env), 0o644); err != nil {
		t.Fatal(err)
	}
	if !scaffold.S3UpgradeNeeded("acme") {
		t.Fatalf("the old project doesn't need the upgrade:\n%s", old)
	}

	// Without --services, in a script, init upgrades and stops there.
	out, err := runInit(t, "acme")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	for _, want := range []string{"Moved acme/ to http://s3.localhost", "added   compose.yml proxy network alias s3.localhost", "updated environments/_shared/base.env", "neptuno up -d"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if got := readFile(t, "acme/compose.yml"); got != compose {
		t.Errorf("compose.yml:\n%s\nwant:\n%s", got, compose)
	}
	if scaffold.S3UpgradeNeeded("acme") {
		t.Error("still needs the upgrade")
	}
}
