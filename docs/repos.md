[← Neptuno](../README.md)

# Adding repos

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

## Subdomains per tenant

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

## Installed packages live in volumes

The `rails` stack keeps installed gems in a `<repo>_bundle` named volume at
`/usr/local/bundle`, and the `node` stack keeps `node_modules` in a
`<repo>_node_modules` volume; `neptuno add` mounts them and declares them in
`compose.yml`. They survive rebuilt and recreated containers, so the Rails
entrypoint's `bundle check || bundle install` only installs when
`Gemfile.lock` changes. Named volumes live inside Docker's (or Podman's) VM, so they run at
native speed on a Mac. To start one over, say for a clean `bundle install`,
select it in the dashboard's Volumes list and press `enter`, or run `neptuno volumes reset <repo>_bundle` (see
[Volumes](dashboard.md#volumes)).

## Stack options

Some stacks offer options, which `neptuno add` shows as a checklist (or set
them with `--with` and `--without`). The `rails` stack has:

| Option | Default | What it does |
| --- | --- | --- |
| `tailwind` | on | `rails new --css=tailwind` and a `css: bin/rails tailwindcss:watch` process |
| `mailpit` | on | Action Mailer in development delivers over SMTP to the project's Mailpit (`SMTP_HOST`, `SMTP_PORT`), so mail shows at `http://mailpit.localhost`; mail links point at `http://<name>.localhost` |
| `action_text` | off | runs `bin/rails action_text:install` |
| `storage_s3` | off | stores Active Storage uploads in the project's SeaweedFS at `http://s3.localhost`, so files redirect to presigned URLs the browser opens (see [Object storage](projects.md#object-storage)): adds `aws-sdk-s3`, a `seaweedfs` service in `config/storage.yml`, the S3 env vars, and creates the bucket, with CORS rules for the app's origins, at container start |
| `playwright` | off | system tests drive the project's shared Playwright browsers: adds `capybara-playwright-driver` and a `test/application_system_test_case.rb` that connects to them, sends every browser request to the app under test so tests can visit any host, and keeps a Playwright trace of each failed test, and adds the `playwright` service if the project lacks it (see [Browser testing with Playwright](testing.md)) |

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

## Customizing a stack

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
