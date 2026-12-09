package add

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/robertoplancarte/neptuno/internal/project"
	"github.com/robertoplancarte/neptuno/internal/scaffold"
)

type fakeRunner struct{ cmds []string }

func (f *fakeRunner) Run(dir, name string, args ...string) error {
	f.cmds = append(f.cmds, filepath.Base(dir)+"$ "+name+" "+strings.Join(args, " "))
	return nil
}
func (f *fakeRunner) Check(dir, name string, args ...string) bool { return true }
func (f *fakeRunner) Output(dir, name string, args ...string) (string, error) {
	return "", nil
}
func (f *fakeRunner) Attach(dir, name string, args ...string) error { return nil }
func (f *fakeRunner) LookPath(string) error                         { return nil }

// newAdder scaffolds a fresh project with `neptuno init`.
func newAdder(t *testing.T) (*Adder, *fakeRunner) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "acme")
	if _, err := scaffold.Init(scaffold.Options{Name: "acme", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	p, err := project.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRunner{}
	return &Adder{Project: p, Runner: f, Log: &bytes.Buffer{}}, f
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAddNewRepoFromStack(t *testing.T) {
	a, f := newAdder(t)
	root := a.Project.Root
	if err := a.Add(Options{Name: "web", Stack: "node"}); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		"repos/web/package.json", "repos/web/server.js", "repos/web/.gitignore",
		"dockerfiles/web/Dockerfile", "procfiles/web/Procfile",
		"environments/web/base.env", "environments/web/local.env",
	} {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Errorf("%s not created", path)
		}
	}
	if got := read(t, filepath.Join(root, "dockerfiles/web/Dockerfile")); !strings.Contains(got, "FROM node:22-slim") {
		t.Errorf("Dockerfile:\n%s", got)
	}

	p, err := project.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Services["web"].DependsOn, ","); got != "postgres,valkey,s3" {
		t.Errorf("web depends_on = %s", got)
	}
	if !p.IsRepo("web") {
		t.Error("web is not a repo after add")
	}
	if caddy := read(t, filepath.Join(root, "Caddyfile")); !strings.Contains(caddy, "http://web.localhost {\n\treverse_proxy web:3000\n}") {
		t.Errorf("Caddyfile:\n%s", caddy)
	}
	// node has no generator, so the only command is git init in the new repo.
	if want := []string{"web$ git init --quiet"}; strings.Join(f.cmds, "\n") != strings.Join(want, "\n") {
		t.Errorf("commands = %q, want %q", f.cmds, want)
	}
}

func TestAddRunsGeneratorInContainer(t *testing.T) {
	a, f := newAdder(t)
	if err := a.Add(Options{Name: "shop", Stack: "rails", Port: 4000}); err != nil {
		t.Fatal(err)
	}
	if len(f.cmds) != 2 || !strings.HasPrefix(f.cmds[0], "acme$ docker compose run --rm --no-deps --build shop sh -c ") ||
		!strings.Contains(f.cmds[0], "rails new . --name=shop --database=postgresql") {
		t.Fatalf("commands = %q", f.cmds)
	}
	if f.cmds[1] != "shop$ git init --quiet" {
		t.Errorf("second command = %q", f.cmds[1])
	}
	root := a.Project.Root
	// rails new runs with --skip-git, which skips .gitignore, so it is
	// written before the generator runs.
	for _, path := range []string{"repos/shop/.gitignore", "repos/shop/.gitattributes"} {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Errorf("%s not created", path)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".neptuno/env/shop.env")); err != nil {
		t.Error("env file not written before the generator ran")
	}
	if !strings.Contains(read(t, filepath.Join(root, "dockerfiles/shop/entrypoint.sh")), "bin/rails db:prepare") {
		t.Error("the rails entrypoint.sh was not written")
	}
	if !strings.Contains(read(t, filepath.Join(root, "Caddyfile")), "reverse_proxy shop:4000") {
		t.Error("--port not used for the Caddy route")
	}

	compose := read(t, filepath.Join(root, "compose.yml"))
	if !strings.Contains(compose, `"./repos/shop:/app", "shop_bundle:/usr/local/bundle"]`) || !strings.Contains(compose, "\n  shop_bundle:\n") {
		t.Errorf("gem volume not mounted and declared:\n%s", compose)
	}
	if procfile := read(t, filepath.Join(root, "procfiles/shop/Procfile")); !strings.Contains(procfile, "css: bin/rails tailwindcss:watch") {
		t.Errorf("default tailwind option missing from the Procfile:\n%s", procfile)
	}

	f.cmds = nil
	if err := a.Add(Options{Name: "shop3", Stack: "rails", NoGenerate: true, With: []string{"storage_s3"}, Without: []string{"tailwind"}}); err != nil {
		t.Fatal(err)
	}
	if env := read(t, filepath.Join(root, "environments/shop3/base.env")); !strings.Contains(env, "S3_BUCKET=shop3-development") {
		t.Errorf("storage_s3 env missing:\n%s", env)
	}
	if procfile := read(t, filepath.Join(root, "procfiles/shop3/Procfile")); strings.Contains(procfile, "tailwind") {
		t.Errorf("tailwind is off but in the Procfile:\n%s", procfile)
	}
	if err := a.Add(Options{Name: "shop4", Stack: "rails", With: []string{"nope"}}); err == nil {
		t.Error("accepted an unknown option")
	}

	f.cmds = nil
	if err := a.Add(Options{Name: "shop2", Stack: "rails", NoGenerate: true}); err != nil {
		t.Fatal(err)
	}
	if len(f.cmds) != 1 || f.cmds[0] != "shop2$ git init --quiet" {
		t.Errorf("--no-generate commands = %q", f.cmds)
	}
}

func TestAddWithURLAddsSubmodule(t *testing.T) {
	a, f := newAdder(t)
	if err := a.Add(Options{Name: "api", URL: "git@github.com:acme/api.git"}); err != nil {
		t.Fatal(err)
	}
	want := "acme$ git submodule add git@github.com:acme/api.git repos/api"
	if len(f.cmds) != 1 || f.cmds[0] != want {
		t.Errorf("commands = %q, want [%q]", f.cmds, want)
	}
}

func TestAddIsRerunnable(t *testing.T) {
	a, _ := newAdder(t)
	root := a.Project.Root
	if err := a.Add(Options{Name: "web", Stack: "node"}); err != nil {
		t.Fatal(err)
	}
	procfile := filepath.Join(root, "procfiles/web/Procfile")
	if err := os.WriteFile(procfile, []byte("web: my edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	compose := read(t, filepath.Join(root, "compose.yml"))
	caddy := read(t, filepath.Join(root, "Caddyfile"))

	p, err := project.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	a.Project = p
	if err := a.Add(Options{Name: "web", Stack: "node"}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, procfile); got != "web: my edit\n" {
		t.Errorf("rerun overwrote the Procfile: %q", got)
	}
	if read(t, filepath.Join(root, "compose.yml")) != compose || read(t, filepath.Join(root, "Caddyfile")) != caddy {
		t.Error("rerun changed compose.yml or the Caddyfile")
	}
}

func TestAddRejectsBadNames(t *testing.T) {
	a, _ := newAdder(t)
	for _, name := range []string{"Web", "_shared", "postgres", "../x"} {
		if err := a.Add(Options{Name: name}); err == nil {
			t.Errorf("Add(%q) succeeded", name)
		}
	}
	if err := a.Add(Options{Name: "x", Stack: "cobol"}); err == nil {
		t.Error("unknown stack accepted")
	}
}

func TestAddIgnoresServicesOnlyInOverride(t *testing.T) {
	a, _ := newAdder(t)
	root := a.Project.Root
	override := "services:\n  web:\n    environment: {DEBUG: \"1\"}\n"
	if err := os.WriteFile(filepath.Join(root, "compose.override.yml"), []byte(override), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := project.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	a.Project = p
	if err := a.Add(Options{Name: "web", Stack: "node"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, filepath.Join(root, "compose.yml")), "\n  web:\n") {
		t.Error("web not added to compose.yml when an override already mentions it")
	}
}

func TestAddWildcardOnExistingRepo(t *testing.T) {
	a, _ := newAdder(t)
	root := a.Project.Root
	if err := a.Add(Options{Name: "shop", Stack: "node"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(t, filepath.Join(root, "Caddyfile")), "*.shop.localhost") {
		t.Fatal("wildcard site without --wildcard")
	}
	// Rerunning with --wildcard keeps everything and widens the site.
	compose := read(t, filepath.Join(root, "compose.yml"))
	p, err := project.Load(root) // each CLI run loads the project afresh
	if err != nil {
		t.Fatal(err)
	}
	a.Project = p
	if err := a.Add(Options{Name: "shop", Wildcard: true}); err != nil {
		t.Fatal(err)
	}
	caddy := read(t, filepath.Join(root, "Caddyfile"))
	if !strings.Contains(caddy, "http://shop.localhost, http://*.shop.localhost {\n\treverse_proxy shop:3000\n}") {
		t.Errorf("Caddyfile:\n%s", caddy)
	}
	if read(t, filepath.Join(root, "compose.yml")) != compose {
		t.Error("compose.yml changed on rerun")
	}
}

func TestAddWithOptionAddsOptInService(t *testing.T) {
	// The built-in stacks set up no browser tests, but a project's own stack
	// option can ask for the opt-in playwright service.
	a, _ := newAdder(t)
	root := a.Project.Root
	stack := "extends: rails\noptions:\n  browser:\n    description: System tests on the shared browsers\n    services: [playwright]\n    env: [\"SYSTEM_TESTS_HOST={{.Name}}\"]\n"
	if err := os.MkdirAll(filepath.Join(root, "stacks/rails"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "stacks/rails/stack.yml"), []byte(stack), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Add(Options{Name: "shop", Stack: "rails", With: []string{"browser"}}); err != nil {
		t.Fatal(err)
	}
	p, err := project.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Services["playwright"]; !ok {
		t.Fatal("compose.yml has no playwright service")
	}
	if deps := p.Services["shop"].DependsOn; !slices.Contains(deps, "playwright") {
		t.Errorf("shop depends_on = %v, want playwright", deps)
	}
	if got := read(t, filepath.Join(root, "Caddyfile")); !strings.Contains(got, "http://playwright.localhost") {
		t.Errorf("Caddyfile:\n%s", got)
	}
	if got := read(t, filepath.Join(root, "environments/shop/base.env")); !strings.Contains(got, "SYSTEM_TESTS_HOST=shop") {
		t.Errorf("base.env:\n%s", got)
	}
}

func TestAddRailsSetsUpNoBrowserTests(t *testing.T) {
	a, f := newAdder(t)
	if err := a.Add(Options{Name: "shop", Stack: "rails"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(t, filepath.Join(a.Project.Root, "compose.yml")), "playwright") {
		t.Error("the rails stack added the playwright service")
	}
	if got := strings.Join(f.cmds, "\n"); strings.Contains(got, "playwright") || strings.Contains(got, "application_system_test_case") {
		t.Errorf("the rails generator still sets up browser tests:\n%s", got)
	}
	a2, _ := newAdder(t)
	if err := a2.Add(Options{Name: "shop", Stack: "rails", With: []string{"playwright"}}); err == nil || !strings.Contains(err.Error(), `no option "playwright"`) {
		t.Errorf("--with playwright: err = %v, want no such option", err)
	}
}

// The rails stack names no database in a variable every process gets: tests
// would otherwise run against the development database. A project made
// before postgres had PGHOST gets it, and its own edits stay.
func TestAddRailsUsesLibpqVariablesNotADatabaseName(t *testing.T) {
	a, _ := newAdder(t)
	root := a.Project.Root
	shared := filepath.Join(root, "environments/_shared/base.env")
	old := strings.Replace(read(t, shared), "PGHOST=postgres\n", "", 1)
	old = strings.Replace(old, "PGPORT=5432\n", "PGPORT=6543\n", 1)
	if err := os.WriteFile(shared, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Add(Options{Name: "shop", Stack: "rails", NoGenerate: true}); err != nil {
		t.Fatal(err)
	}
	if env := read(t, filepath.Join(root, "environments/shop/base.env")); strings.Contains(env, "DATABASE_URL=") || strings.Contains(env, "_development\n") {
		t.Errorf("rails base.env names a database:\n%s", env)
	}
	env := read(t, shared)
	if strings.Count(env, "PGHOST=postgres\n") != 1 || !strings.Contains(env, "PGPORT=6543\n") || strings.Contains(env, "PGPORT=5432") {
		t.Errorf("_shared/base.env not backfilled, or an edit was lost:\n%s", env)
	}
}
