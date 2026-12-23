[← Neptuno](../README.md)

# Environments

Each repo's env is merged from `environments/` in this order, later wins:
`_shared/base.env`, `_shared/<config>.env`, `<repo>/base.env`,
`<repo>/<config>.env`, `_shared/*.local.env`, `<repo>/*.local.env`, the active
[ticket](tickets.md)'s `<repo>.env`, then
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

An env can also change which services a repo needs, so a frontend pointed at
a remote backend doesn't start the local one: see
[Leaving out dependencies](services.md#leaving-out-dependencies).

## Secrets: `*.local.env.example`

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
