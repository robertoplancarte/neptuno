[← Neptuno](../README.md)

# Dashboard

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

A turning orange `✻` after a repo's name means Claude is working there: the
[repo's subagent](claude-code.md#a-subagent-per-repo) is running a task, in
the background or not. `✻2` means two are, and the row's Info tab says for how
long. It covers the Claude the dashboard runs, not one you start elsewhere,
and work the main session does in a repo itself doesn't show. An agent you
stop by hand can stay marked until Claude's next turn ends.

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
the Caddyfile's sites, in groups with a blank line between them, which a
short panel leaves out; terminals with OSC 8 hyperlinks make them clickable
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

In the Info tab, a `●` before a process or MCP server means it is up; its
state is spelled out only when something is wrong. `±` after the branch means
uncommitted changes.

| Key | Does |
| --- | --- |
| `↑` `↓` / `j` `k` | move |
| `←` `→` / `h` `l` / `tab` | jump between the Project box and the tickets, repos, services, volumes and project integration tests lists |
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
| `t` | start a [ticket](#tickets-list) |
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

## The Project box

`↑` from the first repo, or `←` `→` past the lists, puts the cursor on the
**Project** box. The right panel's Info tab then covers the whole project, in
groups like a repo's: how many repos and services are running, each one with
a dot for its state, each MCP server the repos declare and whether it
answers, whether Claude Code (`.mcp.json`) and Claude desktop are set up to
use them, and the project's folder and session. As in a repo's, a state is
spelled out only when it isn't simply running or stopped. Its keys act on everything at once, in the background, so the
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
keyboard: every key goes to Claude, `esc` included, until `ctrl+]`, or a click
outside Claude, gives the keyboard back to the dashboard. Claude keeps running
in the tab while you work elsewhere in the dashboard, where `esc` doesn't quit
while it runs (`q` does), and `c` from anywhere, or `enter` on the tab, returns to it. When
it quits, `enter` starts a new one. Without `claude` installed, the dashboard
opens on the repos instead.

The Project box has a **Lazygit** tab too, for the project's own checkout:
`enter` there, or `g` from any of its tabs, runs lazygit in the project folder
on the host, with the repos as its submodules, and quitting it with `q` comes
back. A repo's Lazygit tab still opens lazygit in `repos/<repo>`.

The mouse works too. A click on a row, a box or a tab goes there, and the
wheel moves through a list or scrolls the right panel. A click anywhere
outside Claude gives the keyboard back to the dashboard, as `ctrl+]` does,
and goes to what you clicked; a click in Claude's panel hands it the keyboard
again, or starts it. While the dashboard has the mouse, hold `shift` (`option`
in macOS Terminal and iTerm2) to select text with it.

## Tickets list

The **Tickets** list, between the Project box and the repos, has your
[tickets](tickets.md), with `●` on the active one. The right panel shows the
ticket's branch, what it runs, and for each repo it changes the branch it is on,
uncommitted changes and how many commits aren't pushed.

| Key | Does |
| --- | --- |
| `enter` | switch to the ticket: it first shows each repo's move and the databases it resets, then `y` goes ahead, and `o` also stops the running repos the ticket doesn't need |
| `u` `s` | start or stop what the active ticket runs |
| `e` | choose the repos the ticket changes and runs; on the active one, `enter` then applies it |
| `p` | push the ticket's branches and open their [pull requests](tickets.md#pull-requests): `y` goes ahead, `d` opens drafts |
| `d` | close the ticket: `y` keeps its branches, `b` deletes the merged ones |
| `t` | start a new ticket, from anywhere in the dashboard |

In the form, `space` changes what the ticket does with a repo: change and run
it, run it unchanged, change it without running it, or leave it out when
something depends on it. An empty list hides in a window under 24 lines.

## Adding a repo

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

## Volumes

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

## Project Integration Tests list

When the project has the `playwright` service, a **Project Integration
Tests** list appears under the volumes. It is for the project's
[integration tests](testing.md#project-integration-tests) in `tests/`, which span
every repo, with a folder per [recording](testing.md#recordings), by name, each
listing its tests in the order they ran: the test's name, whether it failed
or passed, and how long ago it ran. Until you make one,
it says to ask Claude to `/record` what you're working on. Repos' own
failed system tests' traces don't show here: open those from
`http://playwright.localhost/trace/` (see [Traces](testing.md#traces)).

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
its file, a summary of its [history](testing.md#history), and the link that opens it
in Playwright's Trace Viewer, served by the `playwright` service at
`http://playwright.localhost/trace/`, which must be running.

The Actions tab (`]`) lists what you can do to the test or recording under
the cursor, and each action's key works from the list too:

| Key | On a test | On a recording |
| --- | --- | --- |
| `enter` | replay it in the Trace Viewer | open or close it |
| `r` | record its recording again | record it again |
| `h` | show the test's [history](testing.md#history) | |
| `d` | delete its trace | delete the recording |
| `y` | copy its Trace Viewer link | copy the command that records it again |

`r` runs in the background, and the panel shows its last lines. `d` asks
first: `y` deletes, any other key cancels.

`neptuno up` makes the dashboard the first window of the session too, so
attaching lands on it. Quitting it closes that window, and the next `neptuno`
or `neptuno up` brings it back. `neptuno status` prints
the same table once, for scripts and terminals without a TUI.
