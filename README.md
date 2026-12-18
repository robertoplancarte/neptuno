<p align="center">
  <img src=".github/assets/logo_shadow.svg" alt="Neptuno logo" width="200">
</p>

# Neptuno

Neptuno runs your whole multi-repo development environment (every app, its
database, mail, storage and browsers) with one command and one terminal
dashboard. Unlike Tilt, Skaffold or Garden, it needs no Kubernetes: it drives
the tools you already have, docker compose (or Podman) and tmux (or Rex), and
everything it writes is a plain file you can read and edit.

- **One command.** `neptuno up` starts the containers, then runs each repo's
  Procfile processes in tmux panes that are real terminals, so Ctrl-C,
  debuggers and REPLs work.
- **Shared services included.** PostgreSQL 18, Valkey 8, S3-compatible
  storage, a mail catcher, webhooks and Playwright browsers, behind a Caddy
  proxy at `http://<repo>.localhost`.
- **New apps in one line.** Stacks for Rails, Node, Go and Python clone a
  repo or generate a new app inside its container, so you don't need Ruby
  or Node installed.
- **Built for coding agents.** Claude Code runs below the dashboard with a
  subagent per repo, `neptuno exec` to run each repo's tools, and the MCP
  servers your repos serve already wired up.
- **Plain files.** `compose.yml`, `Caddyfile`, Dockerfiles, Procfiles and env
  files live in the project, are yours to edit, and are never overwritten.

![The Neptuno dashboard: repos, services and volumes on the left, details of the selected repo on the right](.github/assets/dashboard.png)

```sh
neptuno init acme && cd acme              # proxy, postgres, valkey, s3, mail…
neptuno add api git@github.com:acme/api.git --stack rails
neptuno up api                            # → http://api.localhost
```

> **Status: early.** Every command in `neptuno --help` works; `sync` is
> planned.

---

## Getting started

You need [Go](https://go.dev/dl/) 1.24 or newer, Docker or
[Podman](#podman), and tmux 3.2 or newer (or [Rex](#tmux-or-rex)). On a Mac:

```sh
brew install go tmux
# and Docker Desktop, or Podman (see the Podman section)
```

1. Install Neptuno:

   ```sh
   go install github.com/robertoplancarte/neptuno/cmd/neptuno@latest
   ```

   If your shell can't find `neptuno` after this, add Go's bin folder to
   your `PATH`: `export PATH="$PATH:$(go env GOPATH)/bin"`.

   The first time you run `neptuno`, `neptuno init`, `add` or `up` in a
   terminal, it shows a menu of the tools it uses (git, Docker or Podman,
   tmux or Rex, Claude Code, lazygit and delta) with the missing ones
   checked, and installs the ones you leave checked with Homebrew. The same
   menu turns lazygit settings on or off: word diffs, hiding
   whitespace-only changes, line counts per file, how far branches are
   ahead of their base, and more. It writes them to lazygit's own config
   file and keeps the rest of it. Press `q` to skip it; run `neptuno doctor`
   to see it again. Set `NEPTUNO_SKIP_DOCTOR=1` to never show it on its own
   (it doesn't in CI). Outside a terminal, `neptuno doctor` prints what is
   installed and which settings are on.

2. Create a project. Keep the checked shared services for now (the Node
   stack below uses PostgreSQL, Valkey and S3):

   ```sh
   neptuno init acme
   cd acme
   ```

3. Add a repo. This one is a new Node app; pass a git URL to clone an
   existing repo instead:

   ```sh
   neptuno add web --stack node
   ```

4. Start it:

   ```sh
   neptuno up web
   ```

   Neptuno builds the image, starts the container and its services, and
   attaches you to the project's tmux session. Open `http://web.localhost`.

5. Run `neptuno` with no arguments in the project to open the dashboard.

## Contents

- [Creating a project](#creating-a-project)
- [Adding repos](#adding-repos)
- [Starting services](#starting-services)
- [Dashboard](#dashboard)
- [Claude Code](#claude-code)
- [MCP servers your repos serve](#mcp-servers-your-repos-serve)
- [Environments](#environments)
- [Development](#development)

---

## Creating a project

```sh
neptuno init acme
cd acme
neptuno compose up -d  # Caddy, PostgreSQL 18, Valkey 8, SeaweedFS, S3 Manager, Mailpit, Hook0
```

In a terminal, `neptuno init` first shows a checklist of the shared
services, all checked but the opt-in Playwright: uncheck the ones the project
doesn't need. Services a
chosen one needs come along (Hook0 brings PostgreSQL and Mailpit). Scripts pass
`--services` to skip the checklist:

```sh
neptuno init acme --services postgres,valkey
neptuno init acme --services=        # only the Caddy proxy
```

Run `neptuno init` again inside the project (or `neptuno init acme` next to
it) to add default services you left out. It lists only the ones the project
doesn't have, appends the picked ones to `compose.yml`, the `Caddyfile` and
`environments/_shared/base.env`, and leaves existing services and your edits
alone. `neptuno init --services hook0` does the same without the checklist.

`neptuno init <name>` creates:

```
acme/
├── compose.yml      # yours to edit: proxy, postgres, valkey, s3, mailpit, hook0
├── Caddyfile        # yours to edit: one http://<repo>.localhost block per repo
├── neptuno.yml      # optional project config
├── AGENTS.md        # tells coding agents in this folder how the project works
├── CLAUDE.md        # @AGENTS.md, so Claude Code reads the same
├── .claude/
│   ├── settings.json  # Claude Code may edit repos/ and run neptuno exec without asking
│   ├── agents/        # a subagent per repo, written by neptuno add
│   ├── commands/      # /<repo>-<cmd> for each command a repo ships in repos/<repo>/.claude
│   └── skills/        # step-by-step guides agents load when a task needs them
├── environments/
│   └── _shared/     # base.env and local.env every repo gets
├── dockerfiles/     # dockerfiles/<repo>/Dockerfile
├── procfiles/       # procfiles/<repo>/Procfile
└── repos/           # repos/<repo>, as git submodules
```

| Service | Image | Reachable at |
| --- | --- | --- |
| Reverse proxy | `caddy:2` | `localhost:80`, `<repo>.localhost` |
| PostgreSQL | `postgres:18` | `localhost:5432` |
| Valkey | `valkey/valkey:8` | `localhost:6379` |
| Object storage | `chrislusf/seaweedfs` | `localhost:8333`, `s3.localhost` |
| Object storage UI | `cloudlena/s3manager` | `s3-manager.localhost` |
| Mail catcher | `axllent/mailpit:v1` | SMTP `localhost:1025`, inbox `localhost:8025`, `mailpit.localhost` |
| Webhooks | `hook0/hook0-api`, `hook0/hook0-output-worker`, `hook0/hook0-frontend` | API `localhost:8081`, dashboard `hook0.localhost` |
| Browsers (opt-in) | `mcr.microsoft.com/playwright` | tests `ws://playwright:3000/`, MCP `playwright.localhost/mcp`, Trace Viewer `playwright.localhost/trace/` |

[Hook0](https://www.hook0.com) keeps its tables in their own schemas of the
shared `postgres` database, which is why that service is PostgreSQL 18: Hook0
needs 18 or later. A one-off `hook0-setup` container creates a `neptuno`
organization and application, and every repo gets `HOOK0_API_URL`
(`http://hook0:8081/api/v1`), `HOOK0_API_TOKEN` (the development master key set
in `compose.yml`), `HOOK0_ORGANIZATION_ID` and `HOOK0_APPLICATION_ID`, so it can
create event types and subscriptions and send events right away. The worker may
deliver to private addresses, so endpoints such as `http://api:3000/webhooks`
reach the repos' containers.

Mailpit keeps every mail sent to it and shows it at `http://mailpit.localhost`;
repos get `SMTP_HOST=mailpit` and `SMTP_PORT=1025`. Hook0 sends its mail
there too. To use the Hook0 dashboard, sign up at `http://hook0.localhost`,
open the confirmation mail in Mailpit, and log in: everyone who signs up joins
the `neptuno` organization, so the dashboard shows the repos' event types,
subscriptions, events and deliveries.

### Object storage

SeaweedFS answers at `http://s3.localhost` from the repos' containers and from
this machine alike, and repos get `S3_ENDPOINT=http://s3.localhost`. Browsers
take every `*.localhost` name to 127.0.0.1, where Caddy listens, and inside
the compose network the `proxy` service has `s3.localhost` as a network
alias:

```yaml
proxy:
  image: caddy:2
  # ...
  networks:
    default:
      aliases: [s3.localhost]
```

S3 SDKs, Active Storage among them, sign presigned URLs for their endpoint's
host. With one name for both sides, a URL signed in a container opens in the
browser, so development works as production does: `url_for(attachment)` and
`image_tag attachment` redirect the browser to a presigned bucket URL, and no
app needs to proxy files through itself. Caddy passes the `Host` header on
unchanged, which SigV4 signatures cover. Use path-style addressing
(`force_path_style: true`): `<bucket>.s3.localhost` reaches nothing.
`localhost:8333` still reaches SeaweedFS directly from this machine.

[S3 Manager](https://github.com/cloudlena/s3manager), the `s3-manager`
service, shows the buckets at `http://s3-manager.localhost`: create and delete
buckets, browse, upload, download and delete files, edit bucket policies and
make download links, which are signed for `http://s3.localhost` so they open
in the browser. It comes checked in `neptuno init` and needs `s3`; projects
made before it get it by running `neptuno init` again.

SeaweedFS reads its users from `seaweedfs/s3.json`. `neptuno`, with the
`neptuno` keys repos and S3 Manager use, is an admin, since SeaweedFS lists
buckets only to a user it knows; `anonymous` lets unsigned requests, such as
`curl`, do anything, as before. Other keys are refused. `neptuno init` adds
the file to projects made before it; recreate the container after with
`neptuno compose up -d s3`.

Things to know:

- `curl` takes every `*.localhost` name to 127.0.0.1 without asking DNS, so
  `curl http://s3.localhost/...` inside a container fails although the setup
  works. Ruby, Node, Python and the AWS SDKs use the system resolver and reach
  the proxy. Test with those, or with `getent hosts s3.localhost`, which
  should print the proxy's address. A script that must use curl can pass
  `--resolve "s3.localhost:80:$(getent hosts s3.localhost | awk '{print $1}')"`.
- Browsers that upload straight to a bucket (Active Storage direct uploads,
  presigned PUTs) need CORS rules on it that allow the app's origin. Buckets
  without rules allow every origin in current SeaweedFS; the rails stack's
  `storage_s3` option sets rules for `S3_CORS_ORIGINS`
  (`http://<repo>.localhost,http://*.<repo>.localhost`) when it creates the
  bucket, as a production bucket would have.
- Rails sends SVGs as `Content-Disposition: attachment` unless
  `config.active_storage.content_types_allowed_inline` includes
  `image/svg+xml`. That is only safe when files come from the storage host,
  never through the app's own origin, where an uploaded SVG's script would run
  as the app.
- If you give the Caddyfile a `request_body` size limit, give the
  `s3.localhost` site a large one, or big uploads fail.
- This works with docker compose and with podman compose (on Podman 4's
  netavark network backend, its default, which serves network aliases).

Projects made before `s3.localhost` reach SeaweedFS at `http://s3:8333`, a name
only containers know, so their presigned URLs don't open in the browser, and
`neptuno up` says so. Run `neptuno init` in the project to move it: it gives
the proxy the alias, changes `http://s3:8333` values in the committed env files
to `http://s3.localhost`, and replaces the bucket setup in rails repos'
`entrypoint.sh`, whose curl couldn't reach the new name. It lists any personal
`*.local.env` file or edited `entrypoint.sh` to change by hand. Then
`neptuno compose build <repo>` for each rails repo with `storage_s3`, and
`neptuno up -d` to recreate the containers with the alias. By hand, it is the
alias above plus `AWS_ENDPOINT` / `S3_ENDPOINT=http://s3.localhost`.

Projects made before PostgreSQL 18 keep `postgres:17` until you change it.
PostgreSQL 18 can't open a 17 data directory and mounts its volume at
`/var/lib/postgresql` instead of `/var/lib/postgresql/data`, so dump your
databases, move to the new image and mount, and restore them before adding
Hook0 to such a project.

## Adding repos

```sh
neptuno add api git@github.com:acme/api.git --stack rails   # clone an existing repo
neptuno add shop --stack rails                               # start a brand-new app
neptuno add worker                                           # blank repo, bring your own toolchain
neptuno stacks                                               # list stacks
```

`neptuno add` writes `dockerfiles/<repo>/Dockerfile`, `procfiles/<repo>/Procfile`
and `environments/<repo>/{base,local}.env`, appends a service to `compose.yml`
and an `http://<repo>.localhost` site to the `Caddyfile`. With a git URL the
repo is cloned into `repos/<repo>` as a submodule. Without one, a new git repo
is created from the stack: `node`, `go` and `python` copy in a small runnable
app, and `rails` runs `rails new` inside the new container, so you don't need
Ruby installed. The `rails` Procfile runs the server (`web`), a Rails console
(`console`) and a bash shell in the container (`shell`), each in its own pane.
Existing files are never overwritten, so `add` can be rerun.

Stacks are folders with a `stack.yml` (description, port, shared services,
optional `generate` command, extra `volumes`, optional `extends`), a `Dockerfile`, an optional
`entrypoint.sh`, a `Procfile`, a `base.env` and an optional `app/` of starter files, all Go templates with
`{{.Name}}`, `{{.Project}}` and `{{.Port}}`. Put your own in `stacks/<name>/` in
the project to add stacks or override the built-in ones.

### Subdomains per tenant

```sh
neptuno add shop --stack rails --wildcard   # new repo
neptuno add shop --wildcard                 # turn it on for a repo you already added
```

`--wildcard` makes the repo's Caddy site `http://shop.localhost, http://*.shop.localhost`,
so `acme.shop.localhost` and any other subdomain reach the same container with
the `Host` header intact. On an existing repo it only widens the site, and if
the proxy is running Caddy reloads it for you (otherwise run
`docker compose restart proxy`). Rails needs no change: development already
allows `.localhost` hosts, and `request.subdomain` returns `acme`. Chrome and
Firefox resolve every `*.localhost` name to 127.0.0.1; Safari and `curl` on
some systems don't, so add `127.0.0.1 acme.shop.localhost` to `/etc/hosts`
for those.

### Installed packages live in volumes

The `rails` stack keeps installed gems in a `<repo>_bundle` named volume at
`/usr/local/bundle`, and the `node` stack keeps `node_modules` in a
`<repo>_node_modules` volume; `neptuno add` mounts them and declares them in
`compose.yml`. They survive rebuilt and recreated containers, so the Rails
entrypoint's `bundle check || bundle install` only installs when
`Gemfile.lock` changes. Named volumes live inside Docker's (or Podman's) VM, so they run at
native speed on a Mac. To start one over, say for a clean `bundle install`,
select it in the dashboard's Volumes list and press `enter`, or run `neptuno volumes reset <repo>_bundle` (see
[Volumes](#volumes)).

### Stack options

Some stacks offer options, which `neptuno add` shows as a checklist (or set
them with `--with` and `--without`). The `rails` stack has:

| Option | Default | What it does |
| --- | --- | --- |
| `tailwind` | on | `rails new --css=tailwind` and a `css: bin/rails tailwindcss:watch` process |
| `mailpit` | on | Action Mailer in development delivers over SMTP to the project's Mailpit (`SMTP_HOST`, `SMTP_PORT`), so mail shows at `http://mailpit.localhost`; mail links point at `http://<name>.localhost` |
| `action_text` | off | runs `bin/rails action_text:install` |
| `storage_s3` | off | stores Active Storage uploads in the project's SeaweedFS at `http://s3.localhost`, so files redirect to presigned URLs the browser opens (see [Object storage](#object-storage)): adds `aws-sdk-s3`, a `seaweedfs` service in `config/storage.yml`, the S3 env vars, and creates the bucket, with CORS rules for the app's origins, at container start |
| `playwright` | off | system tests drive the project's shared Playwright browsers: adds `capybara-playwright-driver` and a `test/application_system_test_case.rb` that connects to them, sends every browser request to the app under test so tests can visit any host, and keeps a Playwright trace of each failed test, and adds the `playwright` service if the project lacks it (see [Browser testing with Playwright](#browser-testing-with-playwright)) |

```sh
neptuno add shop --stack rails --with action_text,storage_s3 --without tailwind
```

Options live in `stack.yml`. Each can add generator flags, commands run right
after the generator, Procfile lines, `base.env` lines and shared services, and
templates can test `{{if .Options.tailwind}}`. A project stack that `extends:`
another can add options or replace one by name:

```yaml
# stacks/rails/stack.yml
extends: rails
options:
  sidekiq:
    description: Sidekiq on Valkey
    after_generate: bundle add sidekiq
    procfile: ["jobs: bundle exec sidekiq"]
    env: ["REDIS_URL=redis://valkey:6379/0"]
    services: [valkey]
```

### Customizing a stack

A stack with `extends:` inherits every setting and file it doesn't define, so
an override only holds what changes. For example, Rails without Minitest, for
teams on RSpec:

```yaml
# stacks/rails/stack.yml  (extends the built-in rails it overrides)
extends: rails
generate: >-
  gem install rails -v '~> 8.1' --no-document &&
  rails new . --name={{.Name}} --database=postgresql
  --skip-git --skip-docker --skip-kamal --skip-thruster --skip-test
```

Its options, Dockerfile, entrypoint.sh, Procfile and base.env still come from
the built-in stack. To start from a full copy instead, run `neptuno stacks copy
rails` (or `neptuno stacks copy rails rails-rspec` for a new stack next to the
original).

### Browser testing with Playwright

```sh
neptuno add shop --stack rails --with playwright
neptuno exec shop -- bin/rails test:system
```

Browsers are big, so instead of putting them in every repo's image Neptuno
runs them once, in an opt-in `playwright` service on the
`mcr.microsoft.com/playwright` image. `neptuno add` with the `playwright`
option adds it to `compose.yml`, the `Caddyfile` and
`environments/_shared/base.env` when the project lacks it, as
`neptuno init --services playwright` does. The container runs two servers:

- `playwright run-server` at `ws://playwright:3000/`, which test suites
  connect to. Every repo gets `PLAYWRIGHT_SERVER_URL`. A client must match
  its Playwright version (1.65), so the Rails option pins
  `playwright-ruby-client` to `~> 1.65.0`; a Node repo would use
  `playwright@1.65` and `chromium.connect(process.env.PLAYWRIGHT_SERVER_URL)`.
- [Playwright MCP](https://github.com/microsoft/playwright-mcp) at
  `http://playwright.localhost/mcp`, a headless Chromium that Claude Code
  drives to click through a repo and check its own work. `neptuno up` and
  `neptuno mcp sync` add it to `.mcp.json` as `playwright` whenever
  `compose.yml` has the service, without anything in `neptuno.yml`.
- Playwright's [Trace Viewer](https://playwright.dev/docs/trace-viewer) at
  `http://playwright.localhost/trace/`, the same one
  `playwright show-trace` serves, which opens the traces repos' system tests
  save (see [Traces](#traces)). The container mounts `repos/` and `tests/`
  read-only to serve them.

Inside the container every `*.localhost` name reaches the proxy: browsers
send those names to the container's own loopback, and a small forwarder
there passes port 80 on to Caddy with the `Host` header intact. So the MCP
browser opens `http://shop.localhost` and `http://acme.shop.localhost` as
yours do. Use URLs on port 80 there, even if you publish the proxy on
another port.

The Rails option writes `test/application_system_test_case.rb` so system
tests use Chromium in that container. The test's Puma listens on every
interface of the repo's container, and the browser reaches it by the repo's
compose name, which the option puts in `SYSTEM_TESTS_HOST`. The repo
`depends_on` the service, so `neptuno up shop` and `neptuno exec shop`
start it too. Screenshots of
failures land in `repos/<repo>/tmp/screenshots` as usual. For a Rails repo
you already have, run `neptuno init --services playwright`, add the two
gems to its test group, and copy that file from a new app made with the
option (its top half goes in `spec/support/system.rb` for RSpec).

#### Subdomains and custom domains

Apps that route by host, such as a multitenant app on `acme.example.com`,
need tests to visit hosts that resolve nowhere in the `playwright`
container, and its server drops Chromium flags such as
`--host-resolver-rules`. So the file makes the app under test the browser's
proxy: it picks the test server's port up front, starts a small proxy in the
test process, and passes it to the Playwright server in the server URL's
`launch-options`. Every request goes to the app whatever its host, Action
Cable's WebSockets included, so a test can

```ruby
visit "http://acme.example.com/"   # Capybara adds the port
```

and Rails sees `request.host == "acme.example.com"`, as with
`acme.shop.localhost`. Nothing in the app changes. The catch is that outside
sites (CDNs, fonts) reach the app too, and HTTPS ones fail:

| Env | Effect |
| --- | --- |
| `SYSTEM_TESTS_PROXY_BYPASS` | comma-separated hosts that go direct, such as `*.googleapis.com,cdn.example.net` |
| `SYSTEM_TESTS_PROXY=off` | no proxy: only `SYSTEM_TESTS_HOST` reaches the app |

A proxy fits better than DNS here: a wildcard resolver in the network could
only answer for names Neptuno picks, such as `*.<repo>.test`, while the
proxy takes any host the app serves, including custom domains, with no
setup outside the test file. Projects get the `neptuno-system-tests` skill,
which walks an agent through this, RSpec, other stacks and traces.

#### Traces

That file also records a Playwright trace of each system test: every
browser action with a screenshot, the DOM before and after, console output
and network calls, to step through in the Trace Viewer. `PLAYWRIGHT_TRACE`
picks which traces are kept:

| `PLAYWRIGHT_TRACE` | Keeps |
| --- | --- |
| `failed` (default) | the traces of tests that fail or error, and of tests declared with `trace: true`; any other test that passes drops its earlier one |
| `all` | every test's trace |
| `off` | none, and nothing is recorded |

To keep one passing test's trace, declare it with `trace: true`, instead of
setting `PLAYWRIGHT_TRACE=all` for the whole run:

```ruby
test "checkout", trace: true do
  # ...
end
```

Choose which tests run the usual Rails way, and each one that runs saves its
own trace:

```sh
neptuno exec shop -- bin/rails test test/system/checkout_test.rb:42
neptuno exec shop -- env PLAYWRIGHT_TRACE=all bin/rails test:system
```

Each test's trace goes to `repos/<repo>/tmp/playwright-traces/<test>.zip`,
replacing that test's last one, with a `.json` beside it that says how the
test went, where it is and the start of its failure. Only browser-driven
tests save traces: unit and integration tests drive no browser, so they have
none. Open them at
`http://playwright.localhost/trace/` by dropping a `.zip` on it, or run
`npx playwright show-trace <file>`.

#### Project integration tests

Playwright tests that drive the project's apps together, through a real
browser, the way a person uses them (sign up in `shop`, check out through
`api`), live in `tests/` at the project root, which `neptuno init` makes
along with the `playwright` service. They belong to no repo, so no repo's
CI runs them: they are for development, to watch a change work, and the
few you promote are a quick sanity check before a deployment. When you ask
Claude for an integration or end-to-end test without saying where, the
instructions Neptuno writes for coding agents have it ask you first:
project level here in `tests/`, or the repo's own suite, which its CI runs.

`tests/` starts with a `package.json` that pins `@playwright/test` to the
`playwright` service's version, a `playwright.config.ts`, and
`support/apps.ts`, whose `appURL("shop", "/checkout")` builds each app's
URL: `http://shop.localhost` in development, or `SHOP_URL` when it is set.

```ts
// tests/checkout/saved-cards.spec.ts
import { test, expect } from "@playwright/test";
import { appURL } from "../support/apps";

test("pays with a saved card", async ({ page }) => {
  await page.goto(appURL("shop", "/checkout"));
  await page.getByRole("button", { name: "Pay" }).click();
  await expect(page.getByText("Paid")).toBeVisible();
});
```

They run in the `playwright` service, in `/tests`, where the browsers are
and `http://<repo>.localhost` reaches each app. `neptuno retest tests
<file:line>...`, [`neptuno record`](#recordings) and the dashboard's `r`
install `package.json` there the first time, and add `--trace on`,
`tmp/playwright-traces` (which git ignores) as the output folder, and a
reporter that saves each test's name, result, location and tags in a
`.json` beside its trace.

To promote a test to the pre-deployment check, tag it:

```ts
test("pays with a saved card", { tag: "@predeploy" }, async ({ page }) => {
```

Then, before a deployment, run only those against the deployed apps, from
wherever you deploy:

```sh
cd tests && npm ci && SHOP_URL=https://staging.shop.example.com API_URL=... npm run predeploy
```

The dashboard shows a test's tags in its panel.

Projects that got the `playwright` service before the Trace Viewer did
have the old service in `compose.yml` and the `Caddyfile`, and ones that
got it before recordings can't open recordings or past runs, and mount
`tests/` read-only, so the integration tests can't run there; the dashboard
says so. To update it, delete the `playwright` service from `compose.yml`
and its site from the `Caddyfile`, then run `neptuno init --services
playwright`. `neptuno record` and `retest` add the files `tests/` lacks.

#### Recordings

A recording is a named folder of integration tests' traces you keep on
purpose, to watch a change working: every test it ran keeps its trace,
passing or not. Ask Claude in the project folder to `/record` what you're
working on, such as `/record paying with a saved card`: it looks at the
repos' changes, finds the tests in `tests/` that cover them, offers to
write the ones missing there, and records them (the `neptuno-record-tests`
skill has the steps). Or record tests yourself, by their paths in
`tests/`:

```sh
neptuno record saved-cards --about "Paying with a saved card" checkout/saved-cards.spec.ts checkout.spec.ts:12
neptuno record saved-cards        # the same tests again
```

`neptuno record` runs them as above and copies their traces to
`tests/recordings/<recording>/`. Recording other tests replaces the
recording's. Its `recording.json` keeps `--about` and the tests, and is the
one file there git doesn't ignore, so a team can share a recording's tests
and each record it. The dashboard's [Project Integration Tests list](#project-integration-tests-list) shows them.

#### History

Every test `neptuno record` runs, and every test you run again with
`neptuno retest` or the dashboard's `r`, also goes to its history in
`tests/history/<repo>/<test>/<run>/`: the trace, how the test went, and
the commits the code was at, with each one's branch and whether it had
uncommitted changes. An integration test's run keeps every repo's commit
and the project's; a repo's own system test's, that repo's. Each test
keeps its last 20 runs, and git ignores them.

```sh
neptuno retest tests checkout.spec.ts:8
neptuno retest shop test/system/checkout_test.rb:12
```

On a trace, `h` in the dashboard opens its test's history: each run with
its result, its commits and where the result changed, and, for the run
under the cursor, its failure and the commits each repo gained since the
run before. `enter` replays that run in the Trace Viewer, so you can step
through how the page behaved at each commit.

## Starting services

```sh
neptuno up            # pick repos and services from a menu
neptuno up api web    # skip the menu
neptuno up --all -d   # everything, without attaching
cd dockerfiles/api && neptuno up   # same as `neptuno up api`
```

`neptuno up` starts the chosen services plus everything they `depends_on`.
Containers start with `docker compose up --detach`. Each repo with a
`procfiles/<repo>/Procfile` gets a window in the `neptuno-<project>` tmux
session, with every Procfile line in a pane of its own, run in the repo's
container with
`docker compose exec <repo>` (through `neptuno container-exec`, see below),
and Neptuno attaches you to that session. `neptuno down [service...]` stops
them again. Run with no arguments inside a repo's folder under `environments/`,
`dockerfiles/`, `procfiles/` or `repos/`, `up`, `down` and `env show` act on
that repo. You need Docker or Podman (see [Podman](#podman)) and tmux 3.2 or
newer installed.

After changing a Dockerfile, `neptuno rebuild [service...]` builds the
image again with `docker compose build` (or Podman's), recreates the
container from it and restarts the repo's processes; its dependencies start
as with `up` but aren't rebuilt. `--no-cache` skips the build cache and
`--pull` fetches newer base images. With no arguments it rebuilds the repo
whose folder you are in, or shows a menu of the services `compose.yml`
builds.

Each process runs in its own pane, so one that crashes or exits leaves the
rest running, and each pane is a real terminal: Ctrl-C, debuggers and REPLs
work as they do in any shell. The panes are labelled with their process
names. Detaching from tmux leaves everything running, and the next
`neptuno up` finds the processes where they are. When a process exits or you
stop it with Ctrl-C, its pane turns into a shell on the host, in the project
folder, with a note on how to run it again: `neptuno restart
<repo>:<process>` (`neptuno restart <repo>` restarts all of a repo's
processes). `neptuno restart` stops a process with SIGTERM, waits for it to
exit (killing it after eight seconds) and runs it again in the same pane.
`exit` or Ctrl-D in a shell closes its pane, and `neptuno restart` opens it
again; once every pane of a repo is closed, `neptuno restart <repo>` starts
the repo's processes again. Each process gets `NEPTUNO_RUN`, the ID of the
run it belongs to (see below).

`neptuno restart` returns once the app is back up, so a test run right after
it doesn't meet the proxy's 502s. It waits for the restarted processes to run
again with new pids, then for the app to answer through the proxy: at `/up`
for a Rails app, which answers once it has booted, and at `/` for others.
Anything but a 502, 503 or 504 counts as up, and a 4xx or 5xx is reported as
a warning. A process that exits while the app boots, or no answer within 90
seconds, fails the restart with a non-zero exit. `--wait 3m` waits longer and
`--no-wait` returns at once. Point the check elsewhere, or turn it off, in
`neptuno.yml`:

```yaml
repos:
  api:
    health: /healthz      # a path on the repo's Caddyfile site, a full URL, or off
```

Older versions of Neptuno ran each repo's processes with
[overmind](https://github.com/DarthSim/overmind), in a tmux server of its own.
If one of those overmind daemons is still running after an upgrade,
`neptuno up`, `restart` and `down` stop it, and `neptuno status` and the
dashboard warn about it until then.

### Podman

Neptuno uses Docker when `docker` is on the PATH and Podman when only
`podman` is, so a Mac with Podman instead of Docker Desktop works as is:
`docker compose ...` becomes `podman compose ...` and `docker volume ...`
becomes `podman volume ...`. Set `NEPTUNO_ENGINE=podman` (or `docker`) to
choose when both are installed, and `NEPTUNO_COMPOSE=podman-compose` to run a
compose command of your own instead of `podman compose`. `neptuno compose
<args>` runs whichever compose this machine uses in the project folder, so
`neptuno compose logs --tail 100 api` works for everyone on a team, and it is
what the scaffolded `AGENTS.md` and skills tell coding agents to run.

On a Mac:

```sh
brew install podman docker-compose
podman machine init && podman machine start
```

`podman compose` hands the work to a compose provider, and Neptuno reads
`compose ps`, `compose config` and `compose up`'s output the way Docker
Compose prints them, so install `docker-compose` (Podman Desktop can install
it too) rather than relying on `podman-compose`. `podman compose` points it at
the Podman machine's socket itself; you don't need `DOCKER_HOST` or Docker's
socket. Neptuno also turns off the "Executing external compose provider"
banner Podman prints on every run, through a `containers.conf` override in
your cache folder, unless you set `CONTAINERS_CONF_OVERRIDE` yourself.

Differences to know about:

- **Reaching the host.** Podman adds both `host.containers.internal` and
  `host.docker.internal` to each container's `/etc/hosts`, so Caddy sites
  that proxy to a `run: host` repo through `host.docker.internal` keep
  working. If an old Podman lacks the second name, use the first.
- **Ports below 1024.** The proxy publishes port 80. That works with Podman
  on a Mac; rootless Podman on Linux needs
  `sudo sysctl net.ipv4.ip_unprivileged_port_start=80`, or change the
  proxy's `ports` in `compose.yml` to `"8080:80"`.
- **Short image names.** `image: postgres:18` and `FROM ruby:3.4` resolve
  on Docker Hub, as Podman's default `registries.conf` does. If yours asks
  which registry to use, write the full name, such as
  `docker.io/library/postgres:18`.
- **Volumes and bind mounts.** Named volumes live in the Podman machine.
  `./repos/<repo>` is shared into it from your Mac, and with rootless
  Podman a container's root user writes files as you, so files the
  containers create in `repos/` are yours on the Mac.

### tmux or Rex

The project's session can live in [tmux](https://github.com/tmux/tmux) or in
[Rex](https://www.superlogical.com/rex/docs/what-is-rex), a terminal with a
multiplexer built in. Neptuno uses Rex when you run it in a Rex terminal, tmux
when you run it in tmux, and otherwise the first of tmux and Rex that is
installed. Set `NEPTUNO_MUX=rex` (or `tmux`) to choose.

In Rex, the session is called `neptuno-<project>` as in tmux, except that
`neptuno` started from a Rex terminal takes over that terminal's session: the tab
it runs in becomes the `neptuno` window, running the dashboard, and it adds the other windows there and remembers the session in `.neptuno/run/rex-session`, and
`neptuno down` closes its windows but leaves the session. (A project already
running in a `neptuno-<project>` session stays there.) Its `neptuno`
window runs the dashboard, and each repo gets a window with a block per process, labelled
`<repo>/<process>`. Rex has no terminal client to attach with, so `neptuno`
outside Rex starts the session and tells you to open it from Rex's session
picker. Process panes start in `repos/<repo>`, so a pane you split off one opens
there too. Each process runs through `neptuno proc-run`, which works like a tmux
pane does: Ctrl-C stops the process and leaves a shell with a note on how to run
it again, and `neptuno restart` runs the process again in the same block. It
records each process's state under `.neptuno/run/<repo>.procs/`, which is where
`neptuno status` reads it from.

### Processes left running in a container

`docker compose exec` doesn't stop what it started when its client goes away,
so a Procfile line that was stopped or lost could keep running in the
container with no owner, holding its port. Neptuno prevents that in two ways:

- Each line runs through `neptuno container-exec`, which starts the command
  with `docker compose exec`, TTY and all, plus a quiet second exec that
  watches it. Stopping or restarting the line forwards the signal to the
  command's process group in the container, and if the line goes away any
  other way (its tmux pane or server killed, the wrapper itself killed), the
  watcher stops the group: TERM, then KILL five seconds later.
- Every command records itself under `/dev/shm/neptuno-procs/<run>/`, where
  the run is a fresh ID each time Neptuno starts a repo's processes. Before `neptuno up`
  starts or reconnects to a repo's processes, and before `neptuno restart`,
  Neptuno stops whatever is recorded under any other run and says so.

Both only signal process groups they recorded, and check that the recorded
process is still the same one, so PID 1, the entrypoint and anything you start
yourself with `docker compose exec` are never touched.

A repo's container runs `sleep infinity` while Neptuno execs the real
processes, and `sleep` never reaps the processes that exit, so `neptuno add`
gives each repo service `init: true`: Docker's init runs as PID 1 and reaps
them. Without it they stay as zombies, which Neptuno doesn't count as
running, and `neptuno up` warns about a repo service that lacks it.

What Neptuno can't clean up safely, it explains. When a process exits because
its port was taken (`Address already in use`) or Rails says `A server is
already running`, `neptuno status` and the dashboard say which process holds it
and whether an earlier run, this run or something started by hand owns it, or
that the pid file is stale. They also warn about overmind daemons an older
Neptuno left running on your machine; `neptuno down <repo>` stops those.

### Setup at container start

Setup that has to finish before any process starts, such as `bundle install`
and `bin/rails db:prepare` in the `rails` stack, goes in
`dockerfiles/<repo>/entrypoint.sh`, which the Dockerfile sets as its
`ENTRYPOINT`. It runs each time the container starts. When a repo has an
`entrypoint.sh`, its processes wait until the script touches
`/dev/shm/neptuno-ready`, or stop with an error if it touches
`/dev/shm/neptuno-failed`; its output is in `docker compose logs <repo>`. If
setup fails, each process window shows the end of its output and how to retry.
The script ends with `exec "$@"` so the container goes on to run its command.

The `rails` entrypoint runs `bin/rails db:prepare`, so the database keeps its
data between starts. To start from a fresh one every time, put
`NEPTUNO_RESET_DB=1` in a git-ignored `environments/<repo>/*.local.env` (for
example `environments/shop/me.local.env`), and every container start drops the
database, migrates and seeds it. For a one-off reset, run
`neptuno up shop --set NEPTUNO_RESET_DB=1`. When `neptuno add` generates a
new app over a database an earlier app of the same name left, the first start
renames its old development and test databases (named in `config/database.yml`)
to `<database>_old_<time>` instead of failing on tables that already exist.
Rebuild the image with `neptuno rebuild <repo>` after changing it.

## Dashboard

Run `neptuno` with no arguments inside a project to open the dashboard. It
runs in the first window of the project's `neptuno-<project>` tmux session,
named `neptuno`: Neptuno creates the session if there is none, puts the
dashboard window back if it was closed, selects it and attaches. Inside tmux
it switches your client to the session instead of nesting one. Without tmux,
or with `neptuno dashboard`, the dashboard runs in the current terminal. It
lists every repo with its state, how many of its processes are
running, its branch, the commit it is at (`*` when the work tree has
uncommitted changes), that commit's date and its envs, with the active one in
brackets (`[local] staging production`), and every other compose service
with its container state and published ports. The row under the cursor shows
more: the commit's subject and author, each process and its state, the
container's health and what it depends on. It refreshes every two seconds,
and loads the project again when `neptuno.yml`, `compose.yml` or `repos/`
change, so a repo added from the dashboard or the shell shows up without
restarting it.

While `neptuno up` gets containers going, from the dashboard or a shell, each
service it starts shows what is happening instead of `stopped`: `pulling`
(with layers done, such as `pulling 3/7`, when one image pulls alone),
`building` (with the Dockerfile step, such as `building 4/9`), `waiting` for
the other images, then `creating` and `starting`, next to a spinner. The row
under the cursor shows how long the phase has run, the build step's
instruction and the last line it printed, and says so when a step such as a
compile has printed nothing for a while. `up` reads this from docker
compose's output, so compose prints it plainly rather than redrawing it in
place.

The screen is split into panels: the project, the repos and the services
stacked on the left with the volumes under them, the focused list's border highlighted, and on the
right a panel for the row under the cursor with five tabs. **Info** has the
details above plus the URLs the row answers on through the proxy, read from
the Caddyfile's sites; terminals with OSC 8 hyperlinks make them clickable
(in tmux, set `terminal-features` to include `hyperlinks`). **Env** has the repo's resolved variables and the file each
came from (as `neptuno env show` prints them), and **Logs** follows the
container's output (`docker compose logs`); a `run: host` repo's output is in
its window. **Lazygit** shows the repo's branch and whether it has
uncommitted changes; press `enter` there, or `g` from any tab, to run
[lazygit](https://github.com/jesseduffield/lazygit) in `repos/<repo>` on the
host. It takes the dashboard's pane until you quit it with `q`. **Actions** lists everything you can do to the row under the
cursor, each with its key, and says why one can't run right now (a stopped
repo has no window to open, say); press `enter` there to pick one with the
arrows, or press its key from anywhere as before. Volumes get the Actions tab
too. The keys run along the bottom. In a terminal under 70×14 it falls back
to a plain list.

| Key | Does |
| --- | --- |
| `↑` `↓` / `j` `k` | move |
| `←` `→` / `h` `l` / `tab` | jump between the Project box and the repos, services, volumes and project integration tests lists |
| `[` `]` | switch the right panel's tab |
| `PgUp` `PgDn` / `ctrl+u` `ctrl+d` | scroll the right panel |
| `space` | select rows; `a` selects all |
| `enter` | open the repo's window |
| `u` | start the selected rows, or the one under the cursor (`neptuno up -d`) |
| `b` | rebuild the image of the service under the cursor and recreate its container (`neptuno rebuild -d`) |
| `s` | stop them (`neptuno down`) |
| `r` | restart a repo's processes |
| `e` | switch a repo's env, then restart it if it is running |
| `c` | move to Claude Code, in the Project box's Claude tab, and hand it the keyboard |
| `g` | open lazygit in the repo's folder, `repos/<repo>`; quit it to come back |
| `v` | open your `$EDITOR` (vim if unset) on the repo's folder, `repos/<repo>`; quit it to come back |
| `m` | copy a repo's MCP URLs, or add its servers to Claude Code |
| `n` | add a repo (see below) |
| `/` | search the focused list, as in vim (see below) |
| `q` | quit |

Each list is sorted by name. `/` opens a search prompt at the bottom for the
focused list, and the cursor jumps to the first matching name as you type;
`enter` keeps the search and `esc` cancels it. While a search is on, `n` and
`N` move to the next and previous match, wrapping around the list, and `esc`
ends it (so `n` adds a repo again). A lowercase search ignores case and one
with a capital letter doesn't, like vim's `smartcase`; `enter` on an empty
prompt repeats the last search. Moving to another list ends the search.

A repo's envs are the `<name>.env` files in `environments/_shared` and
`environments/<repo>` (not `base.env` or `*.local.env`), plus the default.
Picking one with `e` runs `neptuno env use <repo>=<env>`; if the repo is
running, `neptuno up` then recreates its container with the new env and
restarts its processes (a `run: host` repo gets `neptuno restart`).

`u`, `s`, `r` and `e` run in the background, so the dashboard stays up. Each
command's output goes to the Logs tab of every service it acts on, which the
right panel switches to when that includes the row under the cursor: below
the container's output while it runs or after it fails, above it once it
succeeds. The bottom line says when it is done or failed, and a service
takes one command at a time. Starting or restarting a service (`u`, `r`, or `e` on a
running repo) clears its Logs tab, which then shows only that run's output;
stopping it keeps the last run's logs until it starts again.

### The Project box

`↑` from the first repo, or `←` `→` past the lists, puts the cursor on the
**Project** box. The right panel then covers the whole project: every repo
and service with its state, how many are running, each MCP server the repos
declare and whether it answers, and whether `.mcp.json` and Claude desktop
are set up. Its keys act on everything at once, in the background, so the
dashboard stays up:

| Key | Does |
| --- | --- |
| `u` | start every repo and service (`neptuno up --all --detach`) |
| `s` | stop every repo's processes and every container, after you confirm with `y` (`neptuno down` naming each one, so the session and the dashboard stay; containers are stopped, not removed) |
| `r` | restart every running repo's processes |
| `m` | write `.mcp.json` for Claude Code (`neptuno mcp sync`) |
| `g` | open lazygit in the project folder, where the repos are submodules; quit it to come back |
| `enter` | open the project's Actions tab, or on the Claude tab, talk to Claude, or on the Lazygit tab, open lazygit |

Their output goes to the Project box's Logs tab and to every service's.
`↓` goes back to the repos.

The Project box's first tab, **Claude**, before Info, runs Claude Code inside
the dashboard, in the project folder, in a terminal drawn in the right panel
and sized to it. The dashboard opens on it with Claude started and holding the
keyboard: every key goes to Claude until `esc` or `ctrl+]` gives the keyboard
back to the dashboard (so `esc` doesn't reach Claude). Claude keeps running in the tab while you work elsewhere in the
dashboard, and `c` from anywhere, or `enter` on the tab, returns to it. When
it quits, `enter` starts a new one. Without `claude` installed, the dashboard
opens on the repos instead.

The Project box has a **Lazygit** tab too, for the project's own checkout:
`enter` there, or `g` from any of its tabs, runs lazygit in the project folder
on the host, with the repos as its submodules, and quitting it with `q` comes
back. A repo's Lazygit tab still opens lazygit in `repos/<repo>`.

The mouse works too. A click on a row, a box or a tab goes there, and the
wheel moves through a list or scrolls the right panel. A click anywhere
outside Claude gives the keyboard back to the dashboard, as `esc` does,
and goes to what you clicked; a click in Claude's panel hands it the keyboard
again, or starts it. While the dashboard has the mouse, hold `shift` (`option`
in macOS Terminal and iTerm2) to select text with it.

### Adding a repo

`n` opens a form in the right panel that does what `neptuno add` does: type
the repo's name, optionally a git URL to clone (leave it blank to start a new
app), pick a stack with `←` `→`, and tick the stack's options with `space`;
they start at the stack's defaults, and the form shows the
`neptuno add <name> [git-url] --stack ... --with ... --without ...` command it
will run. `wildcard` adds `--wildcard`. `↑` `↓` or `tab` move between fields,
`enter` on **Add repo** (or `ctrl+s` anywhere) runs it in the background, and
`esc` cancels. The form shows the command's output while it runs; once it
succeeds the cursor moves to the new repo with its Logs tab open, and if it
fails the output stays up until `esc`. Cloning over SSH needs a key that
doesn't prompt for a passphrase (an agent works), since the command has no
terminal to ask in.

In a project with no repos yet, the dashboard opens on the empty Repos list,
whose one line is **+ Add a repo**: `enter` or `n` there opens the form, and
`↓` or `→` moves on to the services.

### Volumes

The **Volumes** list, under the services, has the named volumes in
`compose.yml` (as `docker compose config` resolves them), whether docker has
created each and the services that mount it; a service's Info tab names the
ones it mounts. With the cursor on a volume, the right panel says what it
holds (a database, installed gems, npm packages and so on), where each
service mounts it and whether that service is up, docker's driver, creation
time and host path, and how much space it takes and its top-level files and
folders. To see inside, Neptuno runs `du` and `ls` in a running container
that mounts it, or else in a throwaway `busybox` container that mounts it
read-only (docker pulls the image the first time). It looks once when you
select the volume; `f` looks again.

`enter` clears the volume after you confirm with `y`, since its data is gone
for good: Neptuno stops the services that mount it and removes their
containers, which hold on to it, deletes it, then starts again the ones that
were running, which recreates it empty. Clearing the postgres volume gives
postgres a new, empty database, and a Rails app's `<repo>_bundle` volume gets
its gems reinstalled by the entrypoint. It runs in the background like `u`,
and its output goes to the Logs tab of those services and to the volume's
panel. External volumes are left alone.

From the shell, `neptuno volumes` prints the list and
`neptuno volumes reset <volume>...` does the same clear, asking first unless
you pass `--yes`.

### Project Integration Tests list

When the project has the `playwright` service, a **Project Integration
Tests** list appears under the volumes. It is for the project's
[integration tests](#project-integration-tests) in `tests/`, which span
every repo, with a folder per [recording](#recordings), by name, each
listing its tests in the order they ran: the test's name, whether it failed
or passed, and how long ago it ran. Until you make one,
it says to ask Claude to `/record` what you're working on. Repos' own
failed system tests' traces don't show here: open those from
`http://playwright.localhost/trace/` (see [Traces](#traces)).

```
▾ saved-cards/  recording, 3 traces, 1 failed
    CardsTest#saving             ✓ passed  10m
    checkout.spec.ts › pays      ✗ failed  10m
    wallet.spec.ts › lists cards ✓ passed  9m
▸ checkout/  recording, 4 traces
```

`enter` on a folder closes or opens it. On a recording, the right panel
shows what it is about, its tests' command and how they went, and the
command that records it again. On a test, it shows its failure, its tags,
its file, a summary of its [history](#history), and the link that opens it
in Playwright's Trace Viewer, served by the `playwright` service at
`http://playwright.localhost/trace/`, which must be running.

The Actions tab (`]`) lists what you can do to the test or recording under
the cursor, and each action's key works from the list too:

| Key | On a test | On a recording |
| --- | --- | --- |
| `enter` | replay it in the Trace Viewer | open or close it |
| `r` | record its recording again | record it again |
| `h` | show the test's [history](#history) | |
| `d` | delete its trace | delete the recording |
| `y` | copy its Trace Viewer link | copy the command that records it again |

`r` runs in the background, and the panel shows its last lines. `d` asks
first: `y` deletes, any other key cancels.

`neptuno up` makes the dashboard the first window of the session too, so
attaching lands on it. Quitting it closes that window, and the next `neptuno`
or `neptuno up` brings it back. `neptuno status` prints
the same table once, for scripts and terminals without a TUI.

## Claude Code

Claude Code runs on your machine, in the project folder, inside the
dashboard: the dashboard opens on its Project box's Claude tab, running Claude,
when [Claude Code](https://claude.com/claude-code) is installed. One session sees every
repo. It edits the code in `repos/` directly and runs each repo's own tools
in that repo's container, so nothing about Claude lives in the images.

```sh
neptuno claude                 # select the dashboard, opening it (and Claude in it) if needed
neptuno claude -- --continue   # arguments after -- go to claude when the dashboard starts it
```

`c` in the dashboard goes back to Claude from anywhere (see [The Project box](#the-project-box)).

### Running a repo's tools: `neptuno exec`

```sh
neptuno exec api -- bin/rails test
neptuno exec api 'bin/rails db:migrate && bin/rails test'   # one argument runs with sh -c
neptuno exec postgres -- psql -U postgres                   # any compose service
cd repos/api/engines/billing && neptuno exec -- bin/rails test
```

`neptuno exec <repo> -- <command>` runs the command in the repo's container
with `docker compose exec`, so it gets the repo's Ruby, Node or Python, its
packages and its env, and reaches the shared services by name. It starts the
container first, as `neptuno up --detach` does, when it isn't running. Run
from a subfolder of `repos/<repo>`, the command runs in the same folder of
the container (found from the repo's mount in `compose.yml`), and inside a
repo's folder the repo can be left out. It gets a terminal when you have one
and plain output when piped, and exits with the command's status. A `run:
host` repo runs the command in `repos/<repo>` on your machine, with the
repo's env.

### A subagent per repo

Every repo gets a Claude Code [subagent](https://code.claude.com/docs/en/sub-agents)
in `.claude/agents/<repo>.md`, named after it. It changes files in its own
repo only, runs commands with `neptuno exec <repo>`, and ends with a report
of what it changed and checked. The main session hands it work inside one
repo, and splits work across repos into one task per repo that run in
parallel, then checks the results. The `neptuno-delegate-to-repo` skill
spells this out. `neptuno add`, `neptuno up`, `neptuno mcp sync` and
`neptuno claude sync` write a missing one and keep it up to date, and never
overwrite one you edited, so add a repo's own conventions to it.

### A repo's own commands, skills and agents

Repos often ship Claude Code content of their own in `repos/<repo>/.claude/`,
such as the commands, skills and agents a companion gem installs. Claude
Code only loads the project root's `.claude/`, and copying them up wouldn't
work: two repos with the same gem ship commands of the same name, and the
commands expect to run inside the repo, with its paths and tools. So Neptuno
points at them instead:

- Each command in `repos/<repo>/.claude/commands/` gets a wrapper,
  `.claude/commands/<repo>-<command>.md`, shown as `/<repo>-<command>`
  (`commands/foo/bar.md` becomes `/<repo>-foo-bar`, and a name that already
  starts with `<repo>-` keeps it). It carries the command's description,
  prefixed with `(<repo>)`, and its `argument-hint`, and hands the command
  to the repo's subagent, which reads the repo's file, follows it with the
  arguments, and runs tools with `neptuno exec <repo>`. Changes to a
  command reach the root without a sync; adding or removing one needs one.
- The repo's subagent lists the repo's skills and agents, with their
  descriptions, and reads and follows one when a task matches. Subagents
  can't start subagents, so it follows a repo's agent inline. The repo's
  agents aren't exposed at the root: they would run in the main session,
  outside the repo.

Wrappers and subagents start with a `generated by neptuno` comment that
ends in a hash of what Neptuno wrote. Neptuno updates or removes them, and
removes the wrappers whose command or repo is gone, only while the file is
unedited: edit one and it is yours. They are meant to be committed, like the
rest of `.claude/`.

```sh
neptuno claude sync   # after bin/rails hyperdrive:sync, bundle install and the like
```

`neptuno up`, `neptuno add` and `neptuno mcp sync` do the same.

### Permissions

`neptuno init` writes `.claude/settings.json`, which lets Claude edit files
under `repos/` and run `neptuno exec`, `neptuno status`, `neptuno up -d`,
`neptuno restart`, `docker compose ps` and `logs`, and `git -C repos/...`
without asking, and never edit `.neptuno/`. Claude asks before anything
else, such as editing the project's own files or running other commands on
your machine. Claude now runs with your user's access rather than in a
container, so keep the rules narrow; put personal additions in the
git-ignored `.claude/settings.local.json`.

### Projects from before Claude ran on the host

Earlier versions installed Claude Code in every stack's image and ran it in
the repos' containers with `neptuno claude <repo>`. In such a project:

- Delete `AGENTS.md` and `.claude/skills/neptuno-delegate-to-repo` (or merge
  your edits by hand) and run `neptuno mcp sync`, which writes the new
  versions, `.claude/settings.json` and the repos' subagents.
- Optionally drop `"./.neptuno/claude:/root/.claude"` from the repos'
  `volumes` in `compose.yml` and the Claude Code lines from
  `dockerfiles/<repo>/Dockerfile`, then `neptuno rebuild <repo>`.
  `.neptuno/claude` can go too.

## MCP servers your repos serve

When a repo runs an MCP server, declare it in `neptuno.yml` with the path it
answers on. Neptuno finds the host and port in the Caddyfile:

```yaml
repos:
  locke:
    mcp:
      hyperdrive: /_hyperdrive/mcp
```

Claude Code runs on your machine in the project folder, so it reaches the
server through Caddy, at `http://locke.localhost/_hyperdrive/mcp`, from
`.mcp.json` in the project root; the repos' subagents get the same servers.
The opt-in `playwright` service's browser is added the same way, with no
declaration (see [Browser testing with Playwright](#browser-testing-with-playwright)).
That covers Claude in the dashboard, in any terminal and in the Claude
desktop app's Code tab. A repo's app that calls another repo's server from
its container uses the compose address instead, `http://locke:3000/_hyperdrive/mcp`,
since inside a container `locke.localhost` points back at that container.
`neptuno up` rewrites `.mcp.json` each time it runs, and `neptuno mcp sync`
does it without starting anything. Servers
you add to `.mcp.json` yourself are kept, and Claude asks you to approve
the project's servers the first time it starts in the folder.
`neptuno mcp` lists every declared server with both addresses. The
dashboard's **Info** tab shows them for the repo under the cursor, and
whether each one answers. Repos that serve one have `(mcp)` after their
names, and the project panel shows whether `.mcp.json` is current and
whether Claude desktop has the project. `m` opens a menu to copy a server's
URLs or its `claude mcp add` command, or to add it to Claude Code for every
folder (`--scope user`).

### Instructions for coding agents

`neptuno init` writes files that tell coding agents started in the project
folder how the project works, in formats more than one tool reads:

| File | Read by | Holds |
| --- | --- | --- |
| `AGENTS.md` | Cursor, Codex, Copilot and other tools that follow the AGENTS.md convention | the layout, the commands, `neptuno exec`, the subagents, MCP servers |
| `CLAUDE.md` | Claude Code | `@AGENTS.md`, which imports it, plus any notes only for Claude |
| `.claude/settings.json` | Claude Code | the permission rules above |
| `.claude/agents/<repo>.md` | Claude Code | each repo's subagent |
| `.claude/commands/<repo>-<cmd>.md` | Claude Code | a wrapper per command a repo ships, run by its subagent |
| `.claude/commands/record.md` | Claude Code | `/record <what you're working on>`, which [records](#recordings) the project integration tests in `tests/` that show it |
| `.claude/skills/<name>/SKILL.md` | Claude Code, and other tools that support Agent Skills | `neptuno-add-repo`, `neptuno-debug-service`, `neptuno-delegate-to-repo`, `neptuno-record-tests` and `neptuno-system-tests`: step-by-step guides loaded only when a task needs one |

They are yours to edit: add your team's conventions to `AGENTS.md` and your
own skills next to Neptuno's. `neptuno mcp sync` writes any that are
missing into older projects and never touches the ones you have. Each repo
keeps its own `AGENTS.md` or `CLAUDE.md` in `repos/<repo>` for its code.

### Claude desktop chat

Claude desktop's own connectors are reached from Anthropic's servers, so
they can't see `*.localhost`. What it can run is a local server, so Neptuno
provides one:

```sh
neptuno mcp desktop            # add this project to Claude desktop, then restart it
neptuno mcp desktop --remove   # take it out again
```

This adds `neptuno mcp serve --project <folder>` to
`claude_desktop_config.json` as `neptuno-<project>`, along with your `PATH`,
because apps started from the dock don't get your shell's `PATH` and so
couldn't find docker. The server talks MCP over stdio and has two kinds of
tools:

| Tool | Does |
| --- | --- |
| `neptuno_status` | what `neptuno status` prints |
| `neptuno_up`, `neptuno_down`, `neptuno_restart` | start, stop and restart repos and services |
| `neptuno_rebuild` | rebuild images after a Dockerfile change and recreate their containers |
| `neptuno_exec` | run a shell command in a repo's container with `neptuno exec` (or in `repos/<repo>` for `run: host`) |
| `neptuno_logs` | the end of a container's output |
| `neptuno_ask_repo_claude` | hand a task to the repo's subagent, through `claude -p` on your machine, and return its answer |
| `neptuno_mcp_servers` | the declared servers and whether they are reachable |
| `<repo>-<server>__<tool>` | every tool of every declared server, forwarded |

A server whose repo isn't running yet is tried again every 15 seconds and on
each call, and its tools show up once it answers. Only tools are forwarded,
not resources or prompts. Claude desktop asks before it runs a tool, and
`neptuno_exec` can run anything in your containers, so read what it is about
to run. Any other MCP client that starts local servers can run
`neptuno mcp serve` the same way.

## Environments

Each repo's env is merged from `environments/` in this order, later wins:
`_shared/base.env`, `_shared/<config>.env`, `<repo>/base.env`,
`<repo>/<config>.env`, `_shared/*.local.env`, `<repo>/*.local.env`, then
`neptuno up --set KEY=value`.

`*.local.env` files are personal and git-ignored. They come after every
committed file, so your value wins even when a repo commits its own. One in
`_shared/` reaches every repo, including repos added later: a `before_up`
hook can write `environments/_shared/hook0.local.env` once and every repo gets
what it holds. Neptuno resolves env files again after `before_up`, so values
the hook writes apply to the same `up`. A repo's own `*.local.env` still beats a shared one.

```sh
neptuno env use staging                  # whole project
neptuno env use api=staging web=local    # per repo
neptuno env show api                     # merged vars and where each came from
```

### Secrets: `*.local.env.example`

Keep secrets out of git by committing a `<name>.local.env.example` with blank
values next to each git-ignored `<name>.local.env`:

```sh
# environments/web/secrets.local.env.example
# Secrets for web. Ask in #dev for access.

# GitHub token with read:packages, for the private npm registry.
NPM_TOKEN=
SENTRY_DSN= # empty-ok
DEBUG_TOOLBAR= # optional
```

On `neptuno up`, `neptuno add` and the first run in a fresh clone, Neptuno
looks at the examples of the repos and services being started (theirs in
`environments/<repo>/` or `environments/_services/<service>.local.env.example`,
plus `_shared`'s) and, for each `*.local.env` that is missing or lacks keys,
shows the example's top comment and asks for each missing key, with the
comments above it as its description. It offers to reuse the value another
repo's `*.local.env` has for the same key (such as a shared `NPM_TOKEN`), to type
or paste one with the input hidden (a pasted multi-line PEM key is stored on
one line with `\n`), or to skip it. You can also skip the whole file.

A skipped key gets a `CHANGEME_<KEY>` value (empty for `# empty-ok` keys) and a
`# placeholder:` comment, and `.neptuno/state.json` records its name. Keys
marked `# optional` are never asked for. Keys with a value in the example get
that value. A new file keeps the example's comments and order; an existing one
is never rewritten: only the missing keys are appended. Files are written with
mode 0600, and if git doesn't ignore one, Neptuno adds
`/environments/**/*.local.env` to `.gitignore` first and says so. Values are
never printed, logged or saved in `.neptuno/`: messages name keys only.

After `up`, each started repo with placeholders gets a line such as
`web: 1 placeholder secret (NPM_TOKEN) in environments/web/secrets.local.env`.
When a process exits with an error and its last output names a placeholder key,
or reads like a refused login (`401`, `No authorization header was set`), the
process's terminal and `neptuno status` say which placeholder may be why.
`neptuno env show` marks placeholder values.

Without a terminal, as for agents and CI, nothing is asked: missing keys get
placeholders, the list of what to fill in is printed, and the command goes on.

```sh
neptuno secrets                        # walk through every example, placeholders included
neptuno secrets web                    # web's and _shared's
neptuno secrets web --set NPM_TOKEN=…  # fill a key without asking
neptuno secrets --check                # list missing and placeholder keys; non-zero exit if any
neptuno up web --no-secrets-prompt     # don't ask; write placeholders
neptuno secrets init                   # authors: write examples from your *.local.env files
```

`neptuno secrets init` writes an example next to each `*.local.env` that has
none, blanking keys whose names match `SECRET`, `TOKEN`, `KEY`, `PASSWORD` or
`LICENSE` after you confirm or change that list (`--blank`, `--yes` without a
terminal), and asks what each blanked key is for to write it as a comment
(`--describe KEY=text`). Other keys keep their values, so review the examples
before committing them.

## Development

```sh
go test ./...
go run ./cmd/neptuno --help
```
