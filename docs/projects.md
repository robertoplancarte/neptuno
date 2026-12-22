[← Neptuno](../README.md)

# Creating a project

```sh
neptuno init acme
cd acme
neptuno compose up -d  # Caddy, PostgreSQL 18, Valkey 8, SeaweedFS, S3 Manager, Mailpit, Playwright
```

In a terminal, `neptuno init` first shows a checklist of the shared
services, all checked but Hook0, the webhook server: uncheck the ones the
project doesn't need. Services a chosen one needs come along (Hook0 brings
PostgreSQL and Mailpit). Scripts pass `--services` to skip the checklist:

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
├── compose.yml      # yours to edit: proxy, postgres, valkey, s3, mailpit, playwright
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
| Webhooks (opt-in) | `hook0/hook0-api`, `hook0/hook0-output-worker`, `hook0/hook0-frontend` | API `localhost:8081`, dashboard `hook0.localhost` |
| Browsers | `mcr.microsoft.com/playwright` | tests `ws://playwright:3000/`, MCP `playwright.localhost/mcp`, Trace Viewer `playwright.localhost/trace/` |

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

## Object storage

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
