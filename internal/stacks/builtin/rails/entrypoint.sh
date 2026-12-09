#!/bin/sh
# Runs each time the {{.Name}} container starts, before its command. Neptuno
# holds the Procfile's processes until this touches /dev/shm/neptuno-ready,
# or stops them if it touches /dev/shm/neptuno-failed. /dev/shm starts empty
# on every container start. Setup output: neptuno compose logs {{.Name}}
setup() {
  [ -f Gemfile ] || return 0 # no app yet while `neptuno add` runs rails new
  # Gems live in the {{.Name}}_bundle volume, so this only installs what
  # Gemfile.lock added since the last start.
  { bundle check >/dev/null || bundle install; } &&
    set_aside_old_database &&
    prepare_database && rm -f tmp/pids/server.pid || return 1
}
# NEPTUNO_RESET_DB=1 starts every container start from a fresh database:
# drop it, migrate, and seed. Set it for yourself in a git-ignored
# environments/{{.Name}}/*.local.env, or once with
# `neptuno up {{.Name}} --set NEPTUNO_RESET_DB=1`. Otherwise the database
# keeps its data and only gets pending migrations.
prepare_database() {
  case "${NEPTUNO_RESET_DB:-}" in
  1 | true | yes)
    echo "entrypoint.sh: NEPTUNO_RESET_DB is set; dropping, migrating and seeding the database"
    bin/rails db:drop db:create db:migrate db:seed
    ;;
  *) bin/rails db:prepare ;;
  esac
}
# `neptuno add` leaves tmp/neptuno-new-app in an app it generates. Databases
# an earlier app of the same name left behind would make db:prepare fail on
# tables that already exist, so the new app's first start renames them. The
# server comes from PGHOST and the other PG* variables in _shared/base.env.
set_aside_old_database() {
  [ -f tmp/neptuno-new-app ] || return 0
  bundle exec ruby -rpg -rerb -ryaml -e '
    # The development and test database names, from config/database.yml.
    config = YAML.safe_load(ERB.new(File.read("config/database.yml")).result, aliases: true)
    names = %w[development test].flat_map do |env|
      c = config[env] || {}
      c.key?("database") ? [c["database"]] : c.values.grep(Hash).map { |db| db["database"] }
    end.compact.uniq
    pg = PG.connect(dbname: "postgres")
    stamp = Time.now.strftime("%Y%m%d%H%M%S")
    names.each do |name|
      next if pg.exec_params("SELECT 1 FROM pg_database WHERE datname = $1", [name]).ntuples.zero?
      old = "#{name}_old_#{stamp}"
      pg.exec("ALTER DATABASE #{pg.quote_ident(name)} RENAME TO #{pg.quote_ident(old)}")
      puts "entrypoint.sh: #{name} is from an earlier {{.Name}} app; renamed it to #{old}"
    end
  ' && rm -f tmp/neptuno-new-app
}
# The storage_s3 option keeps uploads in this bucket on SeaweedFS, at
# AWS_ENDPOINT, http://s3.localhost: the proxy, by the name browsers use too.
# It is created in the background, as SeaweedFS can take a while to start. 409
# means it already exists, as on every start after the first. curl takes every
# *.localhost name to 127.0.0.1 without asking DNS, so s3_curl hands it the
# address the name has in this container (Ruby and the AWS SDKs ask DNS).
if [ -n "$S3_BUCKET" ] && [ -n "$AWS_ENDPOINT" ]; then
  (
    s3_host=${AWS_ENDPOINT#*://} && s3_host=${s3_host%%/*}
    case "$s3_host" in
    *:*) s3_port=${s3_host##*:} s3_host=${s3_host%:*} ;;
    *) case "$AWS_ENDPOINT" in https:*) s3_port=443 ;; *) s3_port=80 ;; esac ;;
    esac
    s3_curl() {
      s3_ip=$(getent hosts "$s3_host" | awk 'NR == 1 { print $1 }')
      curl -s ${s3_ip:+--resolve "$s3_host:$s3_port:$s3_ip"} "$@"
    }
    for _ in $(seq 1 120); do
      status=$(s3_curl -o /dev/null -w '%{http_code}' -X PUT "$AWS_ENDPOINT/$S3_BUCKET")
      case "$status" in 200 | 409) break ;; esac
      sleep 2
    done
    case "$status" in 200 | 409) ;; *)
      echo "entrypoint.sh: could not create bucket $S3_BUCKET at $AWS_ENDPOINT (last HTTP status: $status)" >&2
      exit 1
      ;;
    esac
    # Pages on S3_CORS_ORIGINS, a comma-separated list, may upload straight to
    # the bucket (Active Storage direct uploads, presigned PUTs), as in
    # production. It is set once: rules the bucket has are left alone.
    [ -n "$S3_CORS_ORIGINS" ] || exit 0
    [ "$(s3_curl -o /dev/null -w '%{http_code}' "$AWS_ENDPOINT/$S3_BUCKET?cors")" = 404 ] || exit 0
    origins=$(printf '%s\n' "$S3_CORS_ORIGINS" | tr ',' '\n' |
      sed -n 's|^ *\([^ ][^ ]*\) *$|<AllowedOrigin>\1</AllowedOrigin>|p' | tr -d '\n')
    s3_curl -f -o /dev/null -X PUT "$AWS_ENDPOINT/$S3_BUCKET?cors" --data-binary "<CORSConfiguration><CORSRule>$origins<AllowedMethod>GET</AllowedMethod><AllowedMethod>HEAD</AllowedMethod><AllowedMethod>PUT</AllowedMethod><AllowedMethod>POST</AllowedMethod><AllowedHeader>*</AllowedHeader><ExposeHeader>ETag</ExposeHeader><MaxAgeSeconds>3600</MaxAgeSeconds></CORSRule></CORSConfiguration>" ||
      echo "entrypoint.sh: could not set the CORS rules of bucket $S3_BUCKET" >&2
  ) &
fi

# Setup's output also goes to /dev/shm/neptuno-setup.log, which the
# processes show if it fails.
{ setup 2>&1; echo $? >/dev/shm/neptuno-setup.status; } | tee /dev/shm/neptuno-setup.log
if [ "$(cat /dev/shm/neptuno-setup.status)" = 0 ]; then
  touch /dev/shm/neptuno-ready
else
  echo "entrypoint.sh: setup failed" | tee -a /dev/shm/neptuno-setup.log >&2
  touch /dev/shm/neptuno-failed
fi
exec "$@"
