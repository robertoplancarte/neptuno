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
  storage, a mail catcher, Playwright browsers and (opt-in) webhooks, behind
  a Caddy proxy at `http://<repo>.localhost`.
- **New apps in one line.** Stacks for Rails, Node, Go and Python clone a
  repo or generate a new app inside its container, so you don't need Ruby
  or Node installed.
- **Built for coding agents.** Claude Code runs inside the dashboard with a
  subagent per repo, `neptuno exec` to run each repo's tools, and the MCP
  servers your repos serve already wired up.
- **Plain files.** `compose.yml`, `Caddyfile`, Dockerfiles, Procfiles and env
  files live in the project and are yours to edit. Neptuno adds to them and
  keeps your changes.

![The Neptuno dashboard: repos, services and volumes on the left, details of the selected repo on the right](.github/assets/dashboard.png)

```sh
neptuno init acme && cd acme              # proxy, postgres, valkey, s3, mail…
neptuno add api git@github.com:acme/api.git --stack rails
neptuno up api                            # → http://api.localhost
```

> **Status: early.** Every command in `neptuno --help` works.

---

## Getting started

You need [Go](https://go.dev/dl/) 1.24 or newer, Docker or
[Podman](docs/services.md#podman), and tmux 3.2 or newer (or [Rex](docs/services.md#tmux-or-rex)). On a Mac:

```sh
brew install go tmux
# and Docker Desktop, or Podman
```

1. Install Neptuno:

   ```sh
   go install github.com/robertoplancarte/neptuno/cmd/neptuno@latest
   ```

   If your shell can't find `neptuno` after this, add Go's bin folder to
   your `PATH`: `export PATH="$PATH:$(go env GOPATH)/bin"`.

   The first run shows a menu of the tools Neptuno uses and installs the
   missing ones you leave checked with Homebrew. It can also set up lazygit.
   Press `q` to skip it; `neptuno doctor` shows it again, and
   `NEPTUNO_SKIP_DOCTOR=1` keeps it from showing on its own.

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

5. Open the dashboard: it is the first window of that session, and running
   `neptuno` in the project from any terminal takes you back to it. From there
   you can start, stop, restart and rebuild everything, and read logs.

6. Stop it all with `neptuno down`.

> The proxy publishes port 80, and the services their usual ports (5432 for
> PostgreSQL, 6379 for Valkey). If another program holds one, stop it or
> change the port in `compose.yml`.

---

## Everyday commands

| Command | Does |
| --- | --- |
| `neptuno` | open the dashboard |
| `neptuno up [service...]` | start repos and services, with their dependencies |
| `neptuno restart <repo>` | restart a repo's processes and wait until the app answers |
| `neptuno rebuild <repo>` | rebuild the image after a Dockerfile change |
| `neptuno exec <repo> -- <command>` | run a command in the repo's container |
| `neptuno env use <repo>=staging` | switch a repo's environment |
| `neptuno ticket use <ticket>` | switch every repo of a ticket to its branch |
| `neptuno status` | print the state of every repo and service |
| `neptuno down` | stop everything |

`neptuno --help` lists the rest.

## Documentation

- **[Projects](docs/projects.md)**: what `neptuno init` creates, the shared
  services and their addresses, S3 storage.
- **[Repos and stacks](docs/repos.md)**: clone or generate apps, wildcard
  subdomains, stack options, your own stacks.
- **[Running services](docs/services.md)**: `up`, `restart` and `rebuild`,
  Podman, tmux or Rex, setup at container start.
- **[Dashboard](docs/dashboard.md)**: panels, keys, volumes.
- **[Environments and secrets](docs/environments.md)**: how env files merge,
  switching between them, sharing which secrets a repo needs.
- **[Tickets](docs/tickets.md)**: work on a change that spans repos, with a
  branch, env values and a fresh database in each.
- **[Browser testing](docs/testing.md)**: Playwright system tests, tests
  across repos, traces and recordings.
- **[Claude Code](docs/claude-code.md)**: `neptuno exec`, a subagent per repo,
  permissions.
- **[MCP servers](docs/mcp.md)**: connect your repos' servers to Claude Code
  and Claude desktop, instructions for other coding agents.

## Development

```sh
go test ./...
go run ./cmd/neptuno --help
```

## License

[MIT](LICENSE)
