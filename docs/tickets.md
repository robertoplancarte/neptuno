[← Neptuno](../README.md)

# Tickets: changes that span repos

A ticket is a branch of the same name in each repo you change, plus env values
those repos get while you work on it. One ticket is active at a time.

```sh
neptuno ticket new ABC-123 api web        # a branch in each, and tickets/ABC-123/
neptuno ticket use ABC-123                # switch to it
neptuno ticket new DEF-456 api --use      # both at once
neptuno ticket list                       # * marks the active one
neptuno ticket pr                         # a pull request in each repo
neptuno ticket close                      # leave the active ticket and delete it
```

`ticket new` fetches each repo and starts the branches from its default branch,
or from `--from develop`. If origin has the branch already, such as a
teammate's, yours tracks it. `--branch feature/login` names the branch when it
isn't the ticket's name.

Tickets are personal. They live in `tickets/`, which git ignores:

```
tickets/ABC-123/
├── ticket.yml
├── api.env       # api's values while the ticket is active
└── web.env
```

The [dashboard](dashboard.md#tickets-list) does all of this too: `t` starts a
ticket.

## What a ticket runs

`ticket.yml` says which repos the ticket changes and what `neptuno up` starts
meanwhile:

```yaml
branch: ABC-123
change: [api, web]        # these get the branch
run: [admin, api, web]    # what to start; the repos in change if left out
without: [billing]        # dependencies to leave out, with what only they need
```

```sh
neptuno ticket new ABC-123 api web --run admin --without billing
neptuno ticket edit ABC-123 --change api,web,docs
neptuno ticket use ABC-123                # applies the changes
```

`--run` adds to the repos the ticket changes, and `--branch-only web` changes
`web` without running it. `ticket edit` replaces the lists you pass and keeps
the others; you can edit the file instead. `ticket use` then creates the branch
and env file a new repo lacks, and puts back a repo you dropped.

While a ticket is active, `neptuno up` with no names starts what it runs and
everything that needs, instead of showing the menu. Names and `--all` still
win, and `neptuno up` in a repo's folder still starts that repo. `without`
applies to every `up`, unless you name the service itself. Leave out only what
the repos can do without; see
[Leaving out dependencies](services.md#leaving-out-dependencies).

## Switching

`neptuno ticket use` shows what it will do to each repo and asks first
(`--yes` doesn't). It then:

1. stops the ticket's repos,
2. checks out the ticket's branch in each,
3. starts what the ticket runs, and what that depends on, with the ticket's env.

Repos that only the previous ticket changes go back to the branch or commit
they were at before it, and restart if they were running. One you moved to
another branch by hand stays there. Repos in no ticket are left alone.

Repos that run and the ticket doesn't need keep running unless you say so when
it asks, or pass `--stop-others`.

If a repo that has to move has uncommitted changes, nothing is switched: commit
or stash them first. If git refuses a checkout for another reason, the repos
already moved go back.

## Env

A ticket's values come after every file in `environments/`, `*.local.env`
included, and before `--set`. They go on top of the env each repo uses, so a
ticket works with `local` and `staging` alike. `neptuno env show api` marks
them with `tickets/ABC-123/api.env`. After changing one, run
`neptuno up -d api`.

An env file for a repo the ticket doesn't change, such as
`tickets/ABC-123/admin.env`, applies too, the next time that repo starts with
`neptuno up`.

## Databases

Each ticket's branch can have its own migrations, so `ticket new` puts
`NEPTUNO_RESET_DB=1` in the env files it writes. Every start of the repo's
container during the ticket then drops the database, migrates and seeds it:
**data you entered by hand is lost on every switch**, and after `neptuno down`
and `up`. Delete that line (not the file) to keep a repo's data.

`neptuno restart <repo>` restarts only the processes, so it keeps the data. To
reset the database on purpose, with or without a ticket:

```sh
neptuno restart api --reset-db
```

The reset is done by the repo's `entrypoint.sh`, which only the `rails` stack
comes with. For other repos, `ticket use` says the database isn't reset; have
[their `entrypoint.sh`](services.md#setup-at-container-start) handle
`NEPTUNO_RESET_DB` to get it. Only the repos in `change` are reset, so another
repo may still hold IDs of records that are gone.

## Pull requests

```sh
neptuno ticket pr            # the active ticket's; --draft for drafts
```

This pushes the ticket's branch in each repo that has commits on it, and opens a
pull request there. Each one's description lists the others. It shows what it
will push and open and asks first (`--yes` doesn't). Uncommitted changes stay
out.

Run it again to push new commits, or after adding a repo: it keeps the pull
requests that are open, opens the missing ones and brings the lists up to date.
It never force-pushes, and leaves out branches that are merged.

New ones are titled after the ticket and the branch's first commit, unless you
pass `--title`. `--body` sets their description and `--base develop` the branch
they merge into. If one repo is public and another private, the links would
name the private repo in public: it says so before asking, and `--no-links`
leaves them out.

It uses GitHub's CLI, [gh](https://cli.github.com), logged in with `gh auth
login`, so the repos have to be on GitHub. Nothing sets the order they merge in:
merge what the others depend on, such as an API, first.

## Closing

`neptuno ticket close` puts the repos back as switching does, then deletes
`tickets/<ticket>/`. The branches stay. `--delete-branches` deletes those
merged into their repo's default branch and keeps the rest; git can't tell
that a squash-merged branch is merged, so it keeps those too.
