[← Neptuno](../README.md)

# Tickets: changes that span repos

A ticket is a branch of the same name in each repo you change, plus env values
those repos get while you work on it. One ticket is active at a time.

```sh
neptuno ticket new ABC-123 api web        # a branch in each, and tickets/ABC-123/
neptuno ticket use ABC-123                # switch to it
neptuno ticket new DEF-456 api --use      # both at once
neptuno ticket list                       # * marks the active one
neptuno ticket close                      # leave the active ticket and delete it
```

`ticket new` fetches each repo and starts the branches from its default branch,
or from `--from develop`. If origin has the branch already, such as a
teammate's, yours tracks it. `--branch feature/login` names the branch when it
isn't the ticket's name.

Tickets are personal. They live in `tickets/`, which git ignores:

```
tickets/ABC-123/
├── ticket.yml    # branch: ABC-123, change: [api, web]
├── api.env       # api's values while the ticket is active
└── web.env
```

To add or remove a repo, edit `change` in `ticket.yml` and run `neptuno ticket
use ABC-123` again. It creates the branch and env file a new repo lacks.

## Switching

`neptuno ticket use` shows what it will do to each repo and asks first
(`--yes` doesn't). It then:

1. stops the ticket's repos,
2. checks out the ticket's branch in each,
3. starts them, and what they depend on, with the ticket's env.

Repos that only the previous ticket changes go back to the branch or commit
they were at before it, and restart if they were running. One you moved to
another branch by hand stays there. Repos in no ticket are left alone.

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

## Closing

`neptuno ticket close` puts the repos back as switching does, then deletes
`tickets/<ticket>/`. The branches stay. `--delete-branches` deletes those
merged into their repo's default branch and keeps the rest; git can't tell
that a squash-merged branch is merged, so it keeps those too.
