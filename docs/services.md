[← Neptuno](../README.md)

# Starting services

```sh
neptuno up            # pick repos and services from a menu
neptuno up api web    # skip the menu
neptuno up --all -d   # everything, without attaching
cd dockerfiles/api && neptuno up   # same as `neptuno up api`
```

`neptuno up` starts the chosen services plus everything they `depends_on`.
When one of them is a repo with a site in the `Caddyfile`, the proxy starts
too, so `http://<repo>.localhost` answers; if its port is taken, `up` warns and
starts the rest. Containers start with `docker compose up --detach`. Each repo with a
`procfiles/<repo>/Procfile` gets a window in the `neptuno-<project>` tmux
session, with every Procfile line in a pane of its own, run in the repo's
container with
`docker compose exec <repo>` (through `neptuno container-exec`, see below),
and Neptuno attaches you to that session. `neptuno down [service...]` stops
them again. Run with no arguments inside a repo's folder under `environments/`,
`dockerfiles/`, `procfiles/` or `repos/`, `up`, `down` and `env show` act on
that repo. You need Docker or Podman (see [Podman](#podman)) and tmux 3.2 or
newer installed.

While a [ticket](tickets.md#what-a-ticket-runs) is active, `neptuno up` with no
names starts what the ticket runs instead of showing the menu.

### Leaving out dependencies

To save memory, start a repo without some of what it depends on, such as a
frontend whose backend runs in your integration environment:

```sh
neptuno up web --without api   # all but api, and what only api needs
neptuno up web --no-deps       # web alone, and the proxy
```

`--without proxy` leaves out the proxy too. The flags apply to that `up` only: a later `up` or `rebuild` starts
everything again. To make it last, tie it to an
[env](environments.md). Point the repo at the remote backend in the env's
file, and list what it still needs there in `neptuno.yml`, or in the
git-ignored `neptuno.local.yml` for you alone:

```sh
# environments/web/integration.env
API_URL=https://api.integration.example.com
```

```yaml
# neptuno.yml
repos:
  web:
    envs:
      integration:
        depends_on: [valkey]   # replaces compose.yml's list; [] for none
```

```sh
neptuno env use web=integration   # or `e` in the dashboard
neptuno up web                    # starts valkey, web and the proxy
neptuno env use web=local         # back to everything
```

Another repo you start still brings what it needs, and `up` never stops
anything: when a service it leaves out is still running, it says so, with
the `neptuno down` that stops it. Leave out only what the repo can run
without: its env must point elsewhere, or not use it. A `*.local.env` file
beats `integration.env`, so check the result with `neptuno env show web`.

Claude Code can set this up for you: ask it to run a repo against
integration. The `neptuno-partial-start` skill has the steps. Projects made
before it get it with `neptuno mcp sync`.

### Rebuilding images

After changing a Dockerfile, `neptuno rebuild [service...]` builds the
image again with `docker compose build` (or Podman's), recreates the
container from it and restarts the repo's processes; its dependencies start
as with `up` but aren't rebuilt. `--no-cache` skips the build cache and
`--pull` fetches newer base images. With no arguments it rebuilds the repo
whose folder you are in, or shows a menu of the services `compose.yml`
builds.

### Processes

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

## Podman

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

## tmux or Rex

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

## Processes left running in a container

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

## Setup at container start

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
`neptuno restart shop --reset-db`. [Tickets](tickets.md#databases) reset it when
you switch between them. When `neptuno add` generates a
new app over a database an earlier app of the same name left, the first start
renames its old development and test databases (named in `config/database.yml`)
to `<database>_old_<time>` instead of failing on tables that already exist.
Rebuild the image with `neptuno rebuild <repo>` after changing it.

## Checking your tools: `neptuno doctor`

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
