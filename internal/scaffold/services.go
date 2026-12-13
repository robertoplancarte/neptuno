package scaffold

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/robertoplancarte/neptuno/internal/composefile"
)

// Service is one of the shared services `neptuno init` can set up.
type Service struct {
	// Name is the compose service name.
	Name string
	// Title and Description are shown in the init menu.
	Title       string
	Description string
	// Address is how repos' containers reach it, such as postgres:5432.
	Address string
	// Hosts are how this machine reaches it, such as localhost:5432.
	Hosts []string
	// Requires lists services it can't run without.
	Requires []string
	// Compose is the service's compose.yml entry, indented two spaces per
	// level, starting with its "name:" line and optionally preceded by
	// comments.
	Compose string
	// Volumes are the named volumes it needs declared.
	Volumes []string
	// Site is its Caddyfile block, if it has one, without a final newline.
	Site string
	// Env holds the lines every repo gets in environments/_shared/base.env.
	Env string
	// Files are files, relative to the project root, that the service
	// needs, such as a folder it mounts: Init and AddServices write each
	// one that is missing.
	Files map[string]string
	// OptIn services start unchecked in the init menu and are left out
	// when init runs without --services. `neptuno add` adds one when a
	// stack option it picks needs it.
	OptIn bool
}

// Proxy is the Caddy reverse proxy, which every project gets: it is what
// serves http://<repo>.localhost.
var Proxy = Service{
	Name:    "proxy",
	Title:   "Caddy",
	Address: "proxy:80",
	Hosts:   []string{"localhost:80", "http://<repo>.localhost"},
	Compose: `proxy:
  image: caddy:2
  ports: ["80:80"]
  volumes:
    - ./Caddyfile:/etc/caddy/Caddyfile:ro
    - caddy:/data
` + indentLines(ProxyAliases, "  "),
	Volumes: []string{"caddy"},
}

// S3Host is the name the s3 service is reached by, from the repos'
// containers and from this machine alike: browsers resolve every *.localhost
// name to 127.0.0.1, where the proxy listens, and containers reach the proxy
// by this network alias. S3 SDKs sign presigned URLs for their endpoint's
// host, so a URL signed in a container opens in a browser too.
const S3Host = "s3.localhost"

// S3Endpoint is the s3 service's endpoint, which repos get as S3_ENDPOINT
// (and Rails repos as AWS_ENDPOINT). Use path-style addressing with it:
// <bucket>.s3.localhost reaches nothing.
const S3Endpoint = "http://" + S3Host

// indentLines puts indent before each of text's lines.
func indentLines(text, indent string) string {
	lines := strings.SplitAfter(text, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = indent + l
		}
	}
	return strings.Join(lines, "")
}

// ProxyAliases are the proxy service's network aliases, its compose entry's
// last lines, at the indentation of its other keys.
const ProxyAliases = `# Containers reach S3 through the proxy by the same name browsers use, so
# presigned URLs signed for ` + S3Host + ` work in both places.
networks:
  default:
    aliases: [` + S3Host + `]
`

// The Playwright the playwright service runs. Test clients must match its
// minor version, as must the rails stack's playwright option.
const (
	PlaywrightVersion    = "1.65.1"
	PlaywrightMinor      = "1.65.0"
	PlaywrightMCPVersion = "0.0.86"
)

// PlaywrightSite is the playwright service's Caddyfile site: Playwright MCP,
// and the Trace Viewer under /trace/ with the traces it opens under /traces/.
const PlaywrightSite = `http://playwright.localhost {
	@traces path /trace /trace/* /traces/*
	handle @traces {
		reverse_proxy playwright:9323
	}
	handle {
		reverse_proxy playwright:8931
	}
}`

// PlaywrightURL is the playwright service's site, unless the proxy is
// published on a port other than 80.
const PlaywrightURL = "http://playwright.localhost"

// SharedTraces names the traces of tests that span repos in Trace Viewer
// links, in place of a repo: they are in tests/tmp/playwright-traces.
const SharedTraces = "_shared"

// RecordingsTraces names the recordings in Trace Viewer links, in place of
// a repo: they are in tests/recordings.
const RecordingsTraces = "_recordings"

// HistoryTraces names the tests' past runs in Trace Viewer links, in place
// of a repo: they are in tests/history.
const HistoryTraces = "_history"

// TraceViewerURL is where this machine opens one of a repo's Playwright
// traces, a file in repos/<repo>/tmp/playwright-traces, or, for repo
// SharedTraces, in tests/tmp/playwright-traces: the playwright service's
// Trace Viewer at site, such as PlaywrightURL, which loads the trace from
// the same server. file is the trace's path in that folder, with forward
// slashes.
func TraceViewerURL(site, repo, file string) string {
	site = strings.TrimRight(site, "/")
	trace := site + "/traces/" + url.PathEscape(repo)
	for _, part := range strings.Split(file, "/") {
		trace += "/" + url.PathEscape(part)
	}
	return site + "/trace/index.html?trace=" + url.QueryEscape(trace)
}

// SharedTestsReadme is tests/README.md, which the playwright service's
// mount of tests/ needs to exist.
const SharedTestsReadme = `# Integration tests

Playwright tests that drive the apps in this project together, through a
real browser, the way a person uses them: sign up in one app, check out in
another. They live here, outside every repo, so no repo's CI runs them.

They are for development first. Ask Claude to ` + "`/record`" + ` what you're working
on: it finds the tests here that cover it, offers to write the missing ones,
and records them, so you can replay each step in the dashboard. Every run
also goes to the test's history, by commit.

A few become a quick sanity check before a deployment: tag them
` + "`@predeploy`" + `, and run only those before you deploy:

` + "```ts" + `
test("pays with a saved card", { tag: "@predeploy" }, async ({ page }) => {
  await page.goto(appURL("shop", "/checkout"));
});
` + "```" + `

` + "```sh" + `
npm run predeploy                      # against the URLs in SHOP_URL, API_URL...
` + "```" + `

## Running them here

They run in the playwright service, in /tests, where the browsers are and
http://<repo>.localhost reaches each app; ` + "`appURL(\"shop\", path)`" + ` in
support/apps.ts builds those URLs, or <REPO>_URL's when it is set, such as
SHOP_URL=https://staging.shop.example.com before a deployment.

` + "```sh" + `
neptuno retest shared checkout.spec.ts:12
neptuno record saved-cards checkout.spec.ts cards.spec.ts:8
` + "```" + `

They install package.json's packages in the service the first time, and
add --trace on, tmp/playwright-traces as the output folder, which git
ignores, and a reporter that saves each test's name, result, location and
tags beside its trace, so the dashboard can name it and run it again.
@playwright/test must stay at the playwright service's version.
`

// SharedTestsPackage is tests/package.json.
const SharedTestsPackage = `{
  "name": "integration-tests",
  "private": true,
  "description": "Playwright tests that drive the project's apps together; see README.md",
  "scripts": {
    "test": "playwright test",
    "predeploy": "playwright test --grep @predeploy"
  },
  "devDependencies": {
    "@playwright/test": "` + PlaywrightVersion + `"
  }
}
`

// SharedTestsConfig is tests/playwright.config.ts.
const SharedTestsConfig = `import { defineConfig } from "@playwright/test";
import path from "path";

// Integration tests across the project's apps. They aren't part of any
// repo's CI: see README.md.
export default defineConfig({
  testDir: ".",
  // Neptuno keeps traces, recordings and past runs in these.
  testIgnore: ["tmp", "recordings", "history"].map((dir) => path.join(__dirname, dir, "**")),
  // Traces of failed tests; neptuno record and retest keep every test's.
  outputDir: "tmp/playwright-traces",
  fullyParallel: true,
  reporter: "list",
  use: {
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
});
`

// SharedTestsApps is tests/support/apps.ts.
const SharedTestsApps = `// appURL is where a test reaches one of the project's apps: <REPO>_URL when
// it is set, such as SHOP_URL for a deployment's sanity check, else
// http://<repo>.localhost, which the playwright service reaches in
// development.
export function appURL(repo: string, path = "/"): string {
  const env = process.env[repo.toUpperCase().replace(/[^A-Z0-9]+/g, "_") + "_URL"];
  return new URL(path, env || ` + "`http://${repo}.localhost`" + `).toString();
}
`

// SharedTestsFiles are the files tests/ starts with, by path from the
// project root.
var SharedTestsFiles = map[string]string{
	"tests/README.md":            SharedTestsReadme,
	"tests/package.json":         SharedTestsPackage,
	"tests/playwright.config.ts": SharedTestsConfig,
	"tests/support/apps.ts":      SharedTestsApps,
}

// WriteSharedTestsFiles writes the SharedTestsFiles root lacks, for
// projects whose tests/ predates them, and returns the paths it wrote.
func WriteSharedTestsFiles(root string) ([]string, error) {
	return writeServiceFiles(root, []Service{{Files: SharedTestsFiles}})
}

// traceServer is the playwright service's web server on port 9323, run with
// the Trace Viewer's folder as its argument. It serves that folder under
// /trace/, the same Trace Viewer `playwright show-trace` serves, and each
// repo's traces at /traces/<repo>/<file>.zip from the read-only /repos
// mount, those of tests that span repos at /traces/_shared/<file>.zip
// from /tests, recordings' at /traces/_recordings/<recording>/<repo>/<file>.zip
// from /tests/recordings, and past runs' at /traces/_history/<repo>/<test>/<run>/trace.zip
// from /tests/history. <file> may be in subfolders. It is single-quoted shell, so it has no single quotes, and its $
// are doubled for compose.
const traceServer = `node -e '
        const http = require("http"), fs = require("fs"), path = require("path");
        const viewer = path.resolve(process.argv[1]);
        const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css",
          ".svg": "image/svg+xml", ".png": "image/png", ".ttf": "font/ttf", ".woff2": "font/woff2",
          ".json": "application/json", ".webmanifest": "application/manifest+json", ".zip": "application/zip" };
        const name = /^[A-Za-z0-9_][A-Za-z0-9_.-]*$$/;
        http.createServer((req, res) => {
          const url = new URL(req.url, "http://localhost");
          let parts, file;
          try { parts = url.pathname.split("/").slice(1).map(decodeURIComponent); } catch { parts = []; }
          if (parts[0] === "trace" && parts.length > 1) {
            file = path.join(viewer, ...parts.slice(1));
            if (!file.startsWith(viewer + path.sep)) file = "";
          } else if (parts[0] === "traces" && parts.length >= 3 && parts.length <= 8 && parts.slice(1).every((p) => name.test(p)) && parts[parts.length - 1].endsWith(".zip")) {
            if (parts[1] === "_recordings") file = path.join("/tests", "recordings", ...parts.slice(2));
            else if (parts[1] === "_history") file = path.join("/tests", "history", ...parts.slice(2));
            else if (parts.length <= 6) file = path.join(parts[1] === "_shared" ? "/tests" : path.join("/repos", parts[1]), "tmp", "playwright-traces", ...parts.slice(2));
          } else if (url.pathname === "/trace") {
            res.writeHead(302, { location: "/trace/index.html" });
            return res.end();
          }
          fs.stat(file || "", (err, st) => {
            if (err || !st.isFile()) {
              res.writeHead(404, { "content-type": "text/plain" });
              return res.end("not found\n");
            }
            res.writeHead(200, { "content-type": types[path.extname(file)] || "application/octet-stream",
              "content-length": st.size, "cache-control": "no-cache" });
            if (req.method === "HEAD") return res.end();
            fs.createReadStream(file).pipe(res);
          });
        }).listen(9323, "0.0.0.0");'`

// DefaultServices are the shared services the init menu offers, in order.
var DefaultServices = []Service{
	{
		Name:        "postgres",
		Title:       "PostgreSQL",
		Description: "PostgreSQL 18 database",
		Address:     "postgres:5432",
		Hosts:       []string{"localhost:5432"},
		// PostgreSQL 18 keeps its data under /var/lib/postgresql/18, so the
		// volume mounts the parent directory rather than .../data.
		Compose: `postgres:
  image: postgres:18
  environment:
    POSTGRES_PASSWORD: postgres
  ports: ["5432:5432"]
  volumes: ["postgres:/var/lib/postgresql"]
`,
		Volumes: []string{"postgres"},
		// The PG* variables are libpq's own, which the pg gem, psql, psycopg,
		// node-postgres and pgx read. They say where the server is but name
		// no database, so each of an app's environments (development, test,
		// Rails' cache and queue databases...) keeps its own database name.
		Env: `DATABASE_HOST=postgres
DATABASE_PORT=5432
DATABASE_USER=postgres
DATABASE_PASSWORD=postgres
PGHOST=postgres
PGPORT=5432
PGUSER=postgres
PGPASSWORD=postgres
`,
	},
	{
		Name:        "valkey",
		Title:       "Valkey",
		Description: "Valkey 8, a Redis-compatible cache and queue",
		Address:     "valkey:6379",
		Hosts:       []string{"localhost:6379"},
		Compose: `valkey:
  image: valkey/valkey:8
  ports: ["6379:6379"]
  volumes: ["valkey:/data"]
`,
		Volumes: []string{"valkey"},
		Env:     "REDIS_URL=redis://valkey:6379\n",
	},
	{
		Name:        "s3",
		Title:       "SeaweedFS S3",
		Description: "SeaweedFS, S3-compatible object storage",
		Address:     S3Endpoint,
		Hosts:       []string{"localhost:8333", "http://s3.localhost"},
		// SeaweedFS reads its users from S3ConfigPath; see S3Config.
		Compose: `s3:
  image: chrislusf/seaweedfs
  command: ` + s3Command + `
  ports: ["8333:8333"]
  volumes: ["s3:/data", "` + s3ConfigMount + `"]
`,
		Volumes: []string{"s3"},
		Files:   map[string]string{S3ConfigPath: S3Config},
		Site:    "http://s3.localhost {\n\treverse_proxy s3:8333\n}",
		// Not http://s3:8333: SDKs sign presigned URLs for the endpoint's
		// host, and browsers can't reach that one. See S3Host.
		Env: `# SeaweedFS S3, through the proxy, by the name browsers use too; use
# path-style addressing (force_path_style) with it.
S3_ENDPOINT=` + S3Endpoint + `
`,
	},
	{
		Name:        "s3-manager",
		Title:       "S3 Manager",
		Description: "S3 Manager, a web UI for the s3 service's buckets and files (needs s3)",
		Address:     "s3-manager:8080",
		Hosts:       []string{"http://s3-manager.localhost"},
		Requires:    []string{"s3"},
		Compose: `# S3 Manager shows the s3 service's buckets at http://s3-manager.localhost:
# create and delete buckets, browse, upload, download and delete files, edit
# bucket policies and make download links. The links are signed for
# http://s3.localhost, so they open in the browser, like the ones repos sign.
s3-manager:
  image: cloudlena/s3manager:v0.13.0
  environment:
    S3_1_NAME: s3
    S3_1_ENDPOINT: s3:8333
    S3_1_ACCESS_KEY_ID: neptuno
    S3_1_SECRET_ACCESS_KEY: neptuno
    S3_1_USE_SSL: "false"
    S3_1_BUCKET_LOOKUP: Path
    S3_1_REGION: us-east-1
    S3_1_PRESIGN_URL: ` + S3Endpoint + `
  depends_on: [s3]
`,
		Site: "http://s3-manager.localhost {\n\treverse_proxy s3-manager:8080\n}",
	},
	{
		Name:        "mailpit",
		Title:       "Mailpit",
		Description: "Mailpit, an SMTP server that catches mail and shows it in a web inbox",
		Address:     "mailpit:1025",
		Hosts:       []string{"localhost:1025", "localhost:8025", "http://mailpit.localhost"},
		Compose: `# Mailpit catches every mail sent to it and shows it at
# http://mailpit.localhost; nothing leaves this machine.
mailpit:
  image: axllent/mailpit:v1
  environment:
    MP_DATABASE: /data/mailpit.db
  ports: ["1025:1025", "8025:8025"]
  volumes: ["mailpit:/data"]
`,
		Volumes: []string{"mailpit"},
		Site:    "http://mailpit.localhost {\n\treverse_proxy mailpit:8025\n}",
		Env: `SMTP_HOST=mailpit
SMTP_PORT=1025
`,
	},
	{
		Name:        "hook0",
		Title:       "Hook0",
		Description: "Hook0 webhook server and dashboard (needs postgres and mailpit)",
		Address:     "hook0:8081",
		Hosts:       []string{"localhost:8081", "http://hook0.localhost"},
		Requires:    []string{"postgres", "mailpit"},
		Compose: `# Hook0 webhook server: the API, a worker that delivers webhooks, the
# dashboard at http://hook0.localhost, and a one-off step that creates the
# "neptuno" organization and application.
# Hook0 keeps its tables in their own schemas of postgres's default
# "postgres" database and needs PostgreSQL 18 or later. Repos get
# HOOK0_API_URL, HOOK0_API_TOKEN and HOOK0_APPLICATION_ID from
# _shared/base.env. HOOK0_API_TOKEN is MASTER_API_KEY below, which may do
# anything: it is for development only. To use the dashboard, sign up at
# http://hook0.localhost and open the confirmation mail in Mailpit, at
# http://mailpit.localhost.
hook0:
  image: hook0/hook0-api:1.0.2
  environment:
    IP: 0.0.0.0
    PORT: "8081"
    DATABASE_URL: postgres://postgres:postgres@postgres:5432/postgres
    APP_URL: http://hook0.localhost
    CORS_ALLOWED_ORIGINS: http://hook0.localhost
    BISCUIT_PRIVATE_KEY: 56ca432f9796d907ed2e7b9370e7caf6d02d6f3979f711e67b5462ba5c4fbc39
    MASTER_API_KEY: 0e070000-0000-4000-8000-00000000000f
    SMTP_CONNECTION_URL: smtp://mailpit:1025
    EMAIL_SENDER_ADDRESS: hook0@neptuno.localhost
  ports: ["8081:8081"]
  depends_on: [postgres, mailpit]
hook0-dashboard:
  image: hook0/hook0-frontend:1.2.1
  environment:
    # The browser calls the API through the proxy, on the dashboard's origin.
    API_ENDPOINT: http://hook0.localhost/api/v1
  depends_on: [hook0]
hook0-setup:
  image: postgres:18
  environment:
    PGHOST: postgres
    PGUSER: postgres
    PGPASSWORD: postgres
  # Waits for the API to create its tables, then adds the organization and
  # application whose ids repos get, and makes everyone who signs up to the
  # dashboard a member. Running it again changes nothing.
  command:
    - sh
    - -c
    - |
      until psql -qtc "select 1 from event.application limit 0" >/dev/null 2>&1; do sleep 1; done
      psql -v ON_ERROR_STOP=1 -qc "
        insert into iam.organization (organization__id, name)
          values ('0e070000-0000-4000-8000-000000000001', 'neptuno') on conflict do nothing;
        insert into event.application (application__id, organization__id, name)
          values ('0e070000-0000-4000-8000-000000000002', '0e070000-0000-4000-8000-000000000001', 'neptuno')
          on conflict do nothing;
        -- Everyone who signs up to the dashboard joins the neptuno organization.
        create or replace function public.neptuno_join_org() returns trigger language plpgsql as '
          begin
            insert into iam.user__organization (user__id, organization__id, role)
              values (new.user__id, ''0e070000-0000-4000-8000-000000000001'', ''editor'')
              on conflict do nothing;
            return null;
          end';
        create or replace trigger neptuno_join_org after insert on iam.user
          for each row execute function public.neptuno_join_org();
        insert into iam.user__organization (user__id, organization__id, role)
          select user__id, '0e070000-0000-4000-8000-000000000001', 'editor' from iam.user
          on conflict do nothing;"
  depends_on: [hook0]
hook0-worker:
  image: hook0/hook0-output-worker:1.0.7
  environment:
    DATABASE_URL: postgres://postgres:postgres@postgres:5432/postgres
    WORKER_NAME: default
    # Let webhooks reach the repos' containers, which have private IPs.
    DISABLE_TARGET_IP_CHECK: "true"
  depends_on:
    hook0-setup:
      condition: service_completed_successfully
`,
		Site: "http://hook0.localhost {\n\treverse_proxy /api/* hook0:8081\n\treverse_proxy hook0-dashboard:80\n}",
		Env: `# Hook0 webhook server. The token is MASTER_API_KEY in compose.yml.
HOOK0_API_URL=http://hook0:8081/api/v1
HOOK0_API_TOKEN=0e070000-0000-4000-8000-00000000000f
HOOK0_ORGANIZATION_ID=0e070000-0000-4000-8000-000000000001
HOOK0_APPLICATION_ID=0e070000-0000-4000-8000-000000000002
`,
	},
	{
		Name:        "playwright",
		Title:       "Playwright",
		Description: "Playwright browsers for every repo's browser tests, and a browser Claude can drive over MCP",
		Address:     "playwright:3000",
		Hosts:       []string{"http://playwright.localhost/mcp"},
		OptIn:       true,
		Compose: `# Playwright runs the browsers every repo shares, so no repo's image needs
# its own. Tests connect to its server at ws://playwright:3000/ (repos get
# PLAYWRIGHT_SERVER_URL), and Claude Code drives a browser through its MCP
# server at http://playwright.localhost/mcp. Inside it, *.localhost reaches
# the proxy, so its browsers open http://<repo>.localhost as yours do. A
# test client must match the server's Playwright version, such as
# playwright-ruby-client ~> ` + PlaywrightMinor + ` for this image.
playwright:
  image: mcr.microsoft.com/playwright:v` + PlaywrightVersion + `-noble
  init: true
  ipc: host
  command:
    - bash
    - -c
    - |
      # Browsers take every *.localhost name to this container's loopback,
      # so port 80 there is passed on to the proxy.
      node -e '
        const net = require("net");
        for (const host of ["127.0.0.1", "::1"]) {
          net.createServer((c) => {
            const p = net.connect(80, "proxy");
            c.pipe(p).pipe(c);
            c.on("error", () => p.destroy());
            p.on("error", () => c.destroy());
          }).on("error", () => {}).listen(80, host);
        }' &
      chrome=$$(ls -d /ms-playwright/chromium-*/chrome-linux*/chrome | head -n 1)
      npx -y @playwright/mcp@` + PlaywrightMCPVersion + ` --headless --no-sandbox --isolated --executable-path "$$chrome" --host 0.0.0.0 --port 8931 --allowed-hosts '*' &
      # One install of Playwright runs the browser server and the Trace Viewer.
      pw=$$(npx -y -p playwright@` + PlaywrightVersion + ` -c 'command -v playwright') || exit 1
      "$$pw" run-server --host 0.0.0.0 --port 3000 &
      ` + traceServer + ` "$$(dirname "$$pw")/../playwright-core/lib/vite/traceViewer" &
      # Stop, so the container shows as exited, when any of them does.
      wait -n
  # The repos' system tests save Playwright traces in
  # repos/<repo>/tmp/playwright-traces, and tests that span repos in
  # tests/tmp/playwright-traces, and neptuno record and retest keep
  # recordings and past runs in tests/recordings and tests/history, which
  # the Trace Viewer reads here. Tests that span repos run here too, in
  # /tests, so it can write their traces.
  volumes: ["playwright:/root/.npm", "./repos:/repos:ro", "./tests:/tests"]
  depends_on: [proxy]
`,
		Volumes: []string{"playwright"},
		Files:   SharedTestsFiles,
		Site:    PlaywrightSite,
		Env: `# Playwright's browser server; a test client must match its version.
PLAYWRIGHT_SERVER_URL=ws://playwright:3000/
`,
	},
}

// ServiceNames returns the names of every service init can set up, in
// menu order.
func ServiceNames() []string {
	names := make([]string, len(DefaultServices))
	for i, s := range DefaultServices {
		names[i] = s.Name
	}
	return names
}

// DefaultServiceNames returns the services a new project gets unless told
// otherwise: all of DefaultServices but the opt-in ones, in order.
func DefaultServiceNames() []string {
	var names []string
	for _, s := range DefaultServices {
		if !s.OptIn {
			names = append(names, s.Name)
		}
	}
	return names
}

// IsOptIn reports whether name is one of the opt-in services.
func IsOptIn(name string) bool {
	s, ok := lookupService(name)
	return ok && s.OptIn
}

// ErrUnknownService is returned for a name that isn't in DefaultServices.
var ErrUnknownService = errors.New("unknown service")

// ResolveServices checks names against DefaultServices and adds the
// services they require. It returns the services in menu order, and the
// names that were added only because something chosen needs them.
func ResolveServices(names []string) (chosen []Service, required []string, err error) {
	want := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if _, ok := lookupService(n); !ok {
			return nil, nil, fmt.Errorf("%q: %w (choose from %s)", n, ErrUnknownService, strings.Join(ServiceNames(), ", "))
		}
		want[n] = true
	}
	asked := map[string]bool{}
	for n := range want {
		asked[n] = true
	}
	// Requirements are one level deep today; loop until nothing changes so
	// deeper chains keep working.
	for changed := true; changed; {
		changed = false
		for n := range want {
			s, _ := lookupService(n)
			for _, r := range s.Requires {
				if !want[r] {
					want[r], changed = true, true
				}
			}
		}
	}
	for _, s := range DefaultServices {
		if want[s.Name] {
			chosen = append(chosen, s)
			if !asked[s.Name] {
				required = append(required, s.Name)
			}
		}
	}
	return chosen, required, nil
}

func lookupService(name string) (Service, bool) {
	for _, s := range DefaultServices {
		if s.Name == name {
			return s, true
		}
	}
	return Service{}, false
}

// composeLines renders a service's compose entry with indent as one level.
func (s Service) composeLines(indent string) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(s.Compose, "\n"), "\n") {
		trimmed := strings.TrimLeft(l, " ")
		levels := (len(l) - len(trimmed)) / 2
		out = append(out, strings.Repeat(indent, levels+1)+trimmed)
	}
	return out
}

// ComposeBlock is the service's compose entry, indented under services:.
func (s Service) ComposeBlock() string {
	return strings.Join(s.composeLines("  "), "\n") + "\n"
}

// ExistingServices returns the names of the DefaultServices that the
// project's compose.yml already defines.
func ExistingServices(root string) ([]string, error) {
	src, err := os.ReadFile(filepath.Join(root, "compose.yml"))
	if err != nil {
		return nil, err
	}
	var cf struct {
		Services map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal(src, &cf); err != nil {
		return nil, fmt.Errorf("compose.yml: %w", err)
	}
	var out []string
	for _, s := range DefaultServices {
		if _, ok := cf.Services[s.Name]; ok {
			out = append(out, s.Name)
		}
	}
	return out, nil
}

// AddServices adds services to an existing project at root: their entries
// and volumes in compose.yml, their sites in the Caddyfile and their
// variables in environments/_shared/base.env. Services compose.yml already
// defines are left alone, as is everything else in those files. It returns
// what it did, one line per change.
func AddServices(root string, names []string) ([]string, error) {
	chosen, _, err := ResolveServices(names)
	if err != nil {
		return nil, err
	}
	have, err := ExistingServices(root)
	if err != nil {
		return nil, err
	}

	composePath := filepath.Join(root, "compose.yml")
	compose, err := os.ReadFile(composePath)
	if err != nil {
		return nil, err
	}
	var todo []Service
	var log []string
	for _, s := range chosen {
		if slices.Contains(have, s.Name) {
			log = append(log, "kept    compose.yml service "+s.Name)
			continue
		}
		if compose, err = composefile.InsertService(compose, s.Name, s.composeLines); err != nil {
			return nil, err
		}
		if compose, err = composefile.DeclareVolumes(compose, s.Volumes); err != nil {
			return nil, err
		}
		todo = append(todo, s)
		log = append(log, "added   compose.yml service "+s.Name)
	}
	if len(todo) == 0 {
		return log, nil
	}
	if err := os.WriteFile(composePath, compose, 0o644); err != nil {
		return nil, err
	}
	if m := oldPostgres.FindSubmatch(compose); m != nil && slices.ContainsFunc(todo, func(s Service) bool { return s.Name == "hook0" }) {
		log = append(log, "note    hook0 needs PostgreSQL 18 or later, and compose.yml's postgres is "+string(m[1])+"; upgrade it before starting hook0")
	}

	written, err := writeServiceFiles(root, todo)
	for _, p := range written {
		log = append(log, "created "+p)
	}
	if err != nil {
		return log, err
	}
	if added, err := appendCaddySites(filepath.Join(root, "Caddyfile"), todo); err != nil {
		return log, err
	} else {
		log = append(log, added...)
	}
	added, err := appendEnv(filepath.Join(root, "environments", "_shared", "base.env"), todo)
	log = append(log, added...)
	return log, err
}

// writeServiceFiles writes the services' Files that root lacks. It returns
// the paths it wrote.
func writeServiceFiles(root string, services []Service) ([]string, error) {
	var log []string
	for _, s := range services {
		paths := make([]string, 0, len(s.Files))
		for p := range s.Files {
			paths = append(paths, p)
		}
		slices.Sort(paths)
		for _, p := range paths {
			target := filepath.Join(root, filepath.FromSlash(p))
			if _, err := os.Lstat(target); err == nil {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return log, err
			}
			if err := os.WriteFile(target, []byte(s.Files[p]), 0o644); err != nil {
				return log, err
			}
			log = append(log, p)
		}
	}
	return log, nil
}

// oldPostgres matches a postgres image older than 18, which Hook0 can't use.
var oldPostgres = regexp.MustCompile(`(?m)^\s*image:\s*["']?(postgres:(?:9|1[0-7])\b[^\s"']*)`)

// BackfillEnv adds to environments/_shared/base.env the variables of the
// named services that it doesn't set yet, such as ones a newer Neptuno gives
// a service the project already has. Variables the file sets are left alone,
// and names that aren't DefaultServices are skipped. It returns what it did,
// one line per service.
func BackfillEnv(root string, names []string) ([]string, error) {
	var services []Service
	for _, n := range names {
		if s, ok := lookupService(n); ok {
			services = append(services, s)
		}
	}
	return appendEnv(filepath.Join(root, "environments", "_shared", "base.env"), services)
}

// appendCaddySites adds the services' sites to the Caddyfile unless it has
// them, or does nothing when the project has no Caddyfile.
func appendCaddySites(path string, services []Service) ([]string, error) {
	src, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var log []string
	text := string(src)
	for _, s := range services {
		if s.Site == "" {
			continue
		}
		host, _, _ := strings.Cut(s.Site, " ")
		if strings.Contains(text, host) {
			continue
		}
		text = strings.TrimRight(text, "\n")
		if text != "" {
			text += "\n\n"
		}
		text += s.Site + "\n"
		log = append(log, "added   Caddyfile site "+host)
	}
	if len(log) == 0 {
		return nil, nil
	}
	return log, os.WriteFile(path, []byte(text), 0o644)
}

// appendEnv adds each service's variables to the shared base.env, skipping
// variables the file already sets.
func appendEnv(path string, services []Service) ([]string, error) {
	src, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	set := map[string]bool{}
	for _, l := range strings.Split(string(src), "\n") {
		if k, _, ok := strings.Cut(strings.TrimSpace(l), "="); ok && !strings.HasPrefix(k, "#") {
			set[strings.TrimPrefix(k, "export ")] = true
		}
	}
	text := string(src)
	var log []string
	for _, s := range services {
		var block []string
		for _, l := range strings.Split(strings.TrimRight(s.Env, "\n"), "\n") {
			if k, _, ok := strings.Cut(l, "="); ok && set[k] {
				continue
			}
			block = append(block, l)
		}
		if !slices.ContainsFunc(block, func(l string) bool { return strings.Contains(l, "=") }) {
			continue
		}
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += strings.Join(block, "\n") + "\n"
		log = append(log, "added   environments/_shared/base.env variables for "+s.Name)
	}
	if len(log) == 0 {
		return nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return log, os.WriteFile(path, []byte(text), 0o644)
}
