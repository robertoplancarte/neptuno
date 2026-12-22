[← Neptuno](../README.md)

# Browser testing with Playwright

```sh
neptuno add shop --stack rails --with playwright
neptuno exec shop -- bin/rails test:system
```

Browsers are big, so instead of putting them in every repo's image Neptuno
runs them once, in a `playwright` service on the
`mcr.microsoft.com/playwright` image. New projects have it unless you uncheck
it. `neptuno add` with the `playwright` option adds it to `compose.yml`, the
`Caddyfile` and `environments/_shared/base.env` when the project lacks it, as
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

## Subdomains and custom domains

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

## Traces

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

## Project integration tests

Check a change without clicking through the apps yourself. Ask Claude in the
project folder, such as "write an integration test that saves a card in the
shop and finds it in the admin", or run `/record` with what you're working
on. The `neptuno-record-tests` skill has it read your changes, write a
Playwright test that clicks through the apps, run it, and record it for you
to replay in the [dashboard](dashboard.md#project-integration-tests-list).

The tests live in `tests/` at the project root, since they can span several
repos. They are temporary: git ignores the folder and no CI runs them.
Delete them when the work is done. A test that should last belongs in a
repo's own suite, which its CI runs, and Claude asks when it can't tell
which you want.

Projects made before `tests/` was ignored get `/tests/` added to their
`.gitignore` by the next `neptuno up` that starts `playwright`,
`neptuno retest tests` or `neptuno record`. A project that commits specs
there is left alone; `!/tests/` in the `.gitignore` says so explicitly. Run
`neptuno mcp sync` to bring the skill up to date, unless you edited it.

`tests/` starts with a `package.json` that pins `@playwright/test` to the
`playwright` service's version, a `playwright.config.ts`, and
`support/apps.ts`, whose `appURL("shop", "/checkout")` builds each app's
URL: `http://shop.localhost`, or `SHOP_URL` when it is set. Neptuno creates
these files again when they are missing, as after a fresh clone.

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
`tmp/playwright-traces` as the output folder, and a
reporter that saves each test's name, result, location and tags in a
`.json` beside its trace.

Projects that got the `playwright` service before the Trace Viewer did
have the old service in `compose.yml` and the `Caddyfile`, and ones that
got it before recordings can't open recordings or past runs, and mount
`tests/` read-only, so the integration tests can't run there; the dashboard
says so. To update it, delete the `playwright` service from `compose.yml`
and its site from the `Caddyfile`, then run `neptuno init --services
playwright`. `neptuno record` and `retest` add the files `tests/` lacks.

## Recordings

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
recording's. Its `recording.json` keeps `--about` and the tests, to record
them again. The dashboard's [Project Integration Tests list](dashboard.md#project-integration-tests-list) shows them.

## History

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
