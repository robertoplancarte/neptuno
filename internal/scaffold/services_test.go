package scaffold

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestResolveServices(t *testing.T) {
	chosen, required, err := ResolveServices([]string{"hook0", "s3"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range chosen {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, ","); got != "postgres,s3,mailpit,hook0" {
		t.Errorf("chosen = %s, want menu order with hook0's requirements", got)
	}
	if got := strings.Join(required, ","); got != "postgres,mailpit" {
		t.Errorf("required = %s", got)
	}
	if _, _, err := ResolveServices([]string{"mysql"}); !errors.Is(err, ErrUnknownService) {
		t.Errorf("unknown service: err = %v", err)
	}
}

func TestInitWithSomeServices(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acme")
	if _, err := Init(Options{Name: "acme", Dir: dir, Services: []string{"valkey"}}); err != nil {
		t.Fatal(err)
	}
	have, err := ExistingServices(dir)
	if err != nil || strings.Join(have, ",") != "valkey" {
		t.Fatalf("services = %v, %v", have, err)
	}
	if agents := read(t, filepath.Join(dir, "AGENTS.md")); !strings.Contains(agents, "`valkey:6379`") || strings.Contains(agents, "postgres:5432") {
		t.Errorf("AGENTS.md lists the wrong services:\n%s", agents)
	}

	log, err := AddServices(dir, []string{"hook0"})
	if err != nil {
		t.Fatal(err)
	}
	if have, _ := ExistingServices(dir); strings.Join(have, ",") != "postgres,valkey,mailpit,hook0" {
		t.Errorf("after add: %v (log %q)", have, log)
	}
	// Running it again changes nothing.
	before, _ := os.ReadFile(filepath.Join(dir, "compose.yml"))
	if _, err := AddServices(dir, []string{"hook0"}); err != nil {
		t.Fatal(err)
	}
	if after := read(t, filepath.Join(dir, "compose.yml")); after != string(before) {
		t.Errorf("second add changed compose.yml")
	}
}

func TestAddHook0WarnsAboutOldPostgres(t *testing.T) {
	dir := t.TempDir()
	compose := "services:\n  postgres:\n    image: postgres:17\n"
	if err := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte(compose), 0o644); err != nil {
		t.Fatal(err)
	}
	log, err := AddServices(dir, []string{"hook0"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(log, "\n"); !strings.Contains(got, "hook0 needs PostgreSQL 18 or later, and compose.yml's postgres is postgres:17") {
		t.Errorf("log = %s", got)
	}
}

func TestDefaultServices(t *testing.T) {
	if got := strings.Join(DefaultServiceNames(), ","); got != "postgres,valkey,s3,s3-manager,mailpit,playwright" || !slices.Contains(ServiceNames(), "hook0") {
		t.Fatalf("defaults %v, all %v", got, ServiceNames())
	}
	dir := filepath.Join(t.TempDir(), "acme")
	if _, err := Init(Options{Name: "acme", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if have, _ := ExistingServices(dir); slices.Contains(have, "hook0") || !slices.Contains(have, "playwright") {
		t.Errorf("a new project got %v, want playwright and not hook0", have)
	}
	if env := read(t, filepath.Join(dir, "environments/_shared/base.env")); strings.Contains(env, "HOOK0_") {
		t.Errorf("a project without hook0 got its variables:\n%s", env)
	}
	if _, err := os.Stat(filepath.Join(dir, "tests/playwright.config.ts")); err != nil {
		t.Error("a new project has no tests/")
	}
}

func TestAddPlaywright(t *testing.T) {
	if !IsOnDemand("playwright") || IsOnDemand("postgres") {
		t.Error("neptuno add should add playwright, and not postgres, when a repo needs it")
	}
	dir := filepath.Join(t.TempDir(), "acme")
	if _, err := Init(Options{Name: "acme", Dir: dir, Services: []string{"postgres"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tests")); err == nil {
		t.Error("a project without playwright got tests/")
	}
	log, err := AddServices(dir, []string{"playwright"})
	if err != nil {
		t.Fatal(err)
	}
	// The service mounts tests/, so it must exist.
	if !slices.Contains(log, "created tests/README.md") || !strings.Contains(read(t, filepath.Join(dir, "tests/README.md")), "tmp/playwright-traces") {
		t.Errorf("AddServices did not make tests/: %q", log)
	}
	compose := read(t, filepath.Join(dir, "compose.yml"))
	for _, want := range []string{
		"image: mcr.microsoft.com/playwright:v" + PlaywrightVersion + "-noble",
		"@playwright/mcp@" + PlaywrightMCPVersion,
		"-p playwright@" + PlaywrightVersion + " -c 'command -v playwright'",
		`"$$pw" run-server --host 0.0.0.0 --port 3000 &`,
		`net.connect(80, "proxy")`,
		`}).listen(9323, "0.0.0.0");' "$$(dirname "$$pw")/../playwright-core/lib/vite/traceViewer" &`,
		`volumes: ["playwright:/root/.npm", "./repos:/repos:ro", "./tests:/tests"]`,
		"\n  playwright:\n",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("compose.yml lacks %q:\n%s", want, compose)
		}
	}
	if got := read(t, filepath.Join(dir, "Caddyfile")); !strings.Contains(got, PlaywrightSite) || !strings.Contains(got, "reverse_proxy playwright:9323") {
		t.Errorf("Caddyfile:\n%s", got)
	}
	if got := read(t, filepath.Join(dir, "environments/_shared/base.env")); !strings.Contains(got, "PLAYWRIGHT_SERVER_URL=ws://playwright:3000/") {
		t.Errorf("base.env:\n%s", got)
	}
}

func TestInitWithPlaywrightMakesTests(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acme")
	created, err := Init(Options{Name: "acme", Dir: dir, Services: []string{"playwright"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(created, "tests/README.md") {
		t.Errorf("created %q", created)
	}
	if got := read(t, filepath.Join(dir, ".gitignore")); !strings.Contains(got, "\n/tests/\n") {
		t.Errorf(".gitignore:\n%s", got)
	}
}

func TestTraceViewerURL(t *testing.T) {
	for _, tc := range []struct{ repo, file, want string }{
		{"shop", "CheckoutTest_test_paying.zip", "http://playwright.localhost/traces/shop/CheckoutTest_test_paying.zip"},
		{SharedTraces, "checkout-chromium/trace.zip", "http://playwright.localhost/traces/_shared/checkout-chromium/trace.zip"},
		{SharedTraces, "a b/trace.zip", "http://playwright.localhost/traces/_shared/a%20b/trace.zip"},
		{RecordingsTraces, "saved-cards/shop/CheckoutTest_test_paying.zip", "http://playwright.localhost/traces/_recordings/saved-cards/shop/CheckoutTest_test_paying.zip"},
	} {
		got := TraceViewerURL(PlaywrightURL+"/", tc.repo, tc.file)
		if want := PlaywrightURL + "/trace/index.html?trace=" + url.QueryEscape(tc.want); got != want {
			t.Errorf("TraceViewerURL(%q, %q) = %q, want %q", tc.repo, tc.file, got, want)
		}
	}
}

func TestS3Manager(t *testing.T) {
	if _, required, err := ResolveServices([]string{"s3-manager"}); err != nil || strings.Join(required, ",") != "s3" {
		t.Errorf("s3-manager requires %v, %v; want s3", required, err)
	}

	// A project made with s3 alone gets S3 Manager when init runs again.
	dir := filepath.Join(t.TempDir(), "acme")
	if _, err := Init(Options{Name: "acme", Dir: dir, Services: []string{"s3"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := AddServices(dir, []string{"s3-manager"}); err != nil {
		t.Fatal(err)
	}
	have, err := ExistingServices(dir)
	if err != nil || strings.Join(have, ",") != "s3,s3-manager" {
		t.Fatalf("services = %v, %v", have, err)
	}
	compose, _ := os.ReadFile(filepath.Join(dir, "compose.yml"))
	for _, want := range []string{"image: cloudlena/s3manager:", "S3_1_ENDPOINT: s3:8333", "S3_1_BUCKET_LOOKUP: Path", "S3_1_PRESIGN_URL: http://s3.localhost", "depends_on: [s3]"} {
		if !strings.Contains(string(compose), want) {
			t.Errorf("compose.yml lacks %q:\n%s", want, compose)
		}
	}
	caddy, _ := os.ReadFile(filepath.Join(dir, "Caddyfile"))
	if !strings.Contains(string(caddy), "http://s3-manager.localhost {\n\treverse_proxy s3-manager:8080\n}") {
		t.Errorf("Caddyfile:\n%s", caddy)
	}
}
