[← Neptuno](../README.md)

# MCP servers your repos serve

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
declaration (see [Browser testing with Playwright](testing.md)).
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

## Instructions for coding agents

`neptuno init` writes files that tell coding agents started in the project
folder how the project works, in formats more than one tool reads:

| File | Read by | Holds |
| --- | --- | --- |
| `AGENTS.md` | Cursor, Codex, Copilot and other tools that follow the AGENTS.md convention | the layout, the commands, `neptuno exec`, the subagents, MCP servers |
| `CLAUDE.md` | Claude Code | `@AGENTS.md`, which imports it, plus any notes only for Claude |
| `.claude/settings.json` | Claude Code | [permission rules](claude-code.md#permissions) |
| `.claude/agents/<repo>.md` | Claude Code | each repo's subagent |
| `.claude/commands/<repo>-<cmd>.md` | Claude Code | a wrapper per command a repo ships, run by its subagent |
| `.claude/commands/record.md` | Claude Code | `/record <what you're working on>`, which [records](testing.md#recordings) the project integration tests in `tests/` that show it |
| `.claude/skills/<name>/SKILL.md` | Claude Code, and other tools that support Agent Skills | `neptuno-add-repo`, `neptuno-debug-service`, `neptuno-delegate-to-repo`, `neptuno-partial-start`, `neptuno-record-tests` and `neptuno-system-tests`: step-by-step guides loaded only when a task needs one |

They are yours to edit: add your team's conventions to `AGENTS.md` and your
own skills next to Neptuno's. `neptuno mcp sync` writes any that are
missing into older projects, brings the browser test skills and `/record` up to
date if nobody edited them, and never touches the rest. Each repo
keeps its own `AGENTS.md` or `CLAUDE.md` in `repos/<repo>` for its code.

## Claude desktop chat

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
