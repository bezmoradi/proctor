#!/bin/sh
set -eu
umask 077
for tool in docker python3 curl; do
  command -v "$tool" >/dev/null || { echo "up.sh needs $tool on PATH" >&2; exit 1; }
done
docker build -q -t proctor-drivers-desktop-base drivers/desktop/image >/dev/null
docker compose -f examples/drivers/compose.yaml up -d --build --wait
docker exec proctor-drivers-cassandra cqlsh -u cassandra -p cassandra -f /init/cassandra.cql

rabbitmq_admin=admin:drivers-admin
mq() {
  curl -fsS -u "$rabbitmq_admin" -H 'content-type: application/json' -X PUT "http://127.0.0.1:27673/api/$1" -d "$2"
}
mq users/proctor '{"password":"drivers-proctor","tags":""}'
mq 'permissions/%2F/proctor' '{"configure":"^(amq\\.gen-.*)$","write":"^(amq\\.gen-.*|events|amq\\.default)$","read":"^(amq\\.gen-.*|events)$"}'
mq users/publisher '{"password":"drivers-publisher","tags":""}'
mq 'permissions/%2F/publisher' '{"configure":"^(amq\\.gen-.*)$","write":"^(amq\\.gen-.*|events)$","read":"^(amq\\.gen-.*|events)$"}'
mq users/monitor '{"password":"drivers-monitor","tags":"monitoring"}'
mq 'permissions/%2F/monitor' '{"configure":"^$","write":"^$","read":"^$"}'
mq 'exchanges/%2F/events' '{"type":"topic","durable":true}'
mq 'queues/%2F/orders.work' '{"durable":true,"arguments":{"x-message-ttl":30000}}'

db=$PROCTOR_INSTANCE_DIR/sqlite/app.db
mkdir -p "$PROCTOR_INSTANCE_DIR/sqlite"
python3 -I -c 'import sqlite3, sys; c = sqlite3.connect(sys.argv[1]); c.execute("CREATE TABLE IF NOT EXISTS notes (id TEXT PRIMARY KEY, body TEXT NOT NULL, stars INTEGER, score REAL, raw BLOB)"); c.commit()' "$db"

sims() {
  sim=$(command -v proctor-sim) || { echo "up.sh needs proctor-sim on PATH" >&2; exit 1; }
  root=examples/drivers/proctor/environments
  sms=$PROCTOR_INSTANCE_DIR/sms.jsonl
  : >"$sms"
  "$sim" grpc --file "$root/sims/notes.yaml" --addr 127.0.0.1:30198 </dev/null >>"$PROCTOR_INSTANCE_DIR/grpc.log" 2>&1 &
  echo $! >"$PROCTOR_INSTANCE_DIR/grpc.pid"
  "$sim" oidc --file "$root/sims/identity.yaml" --addr 127.0.0.1:30196 </dev/null >>"$PROCTOR_INSTANCE_DIR/oidc.log" 2>&1 &
  echo $! >"$PROCTOR_INSTANCE_DIR/oidc.pid"
  SMS_FILE=$sms python3 -I "$root/fakes/sms.py" 30197 </dev/null >>"$PROCTOR_INSTANCE_DIR/sms.log" 2>&1 &
  echo $! >"$PROCTOR_INSTANCE_DIR/sms.pid"
  listening 30196 oidc
  listening 30197 sms
  listening 30198 grpc
}

listening() {
  tries=0
  until curl -s -o /dev/null "http://127.0.0.1:$1/__proctor/routes"; do
    tries=$((tries + 1))
    [ "$tries" -le 100 ] || { echo "up.sh: nothing listens on 127.0.0.1:$1; $2.log says:" >&2; cat "$PROCTOR_INSTANCE_DIR/$2.log" >&2; exit 1; }
    sleep 0.1
  done
}

pinned_repo() {
  repo=$PROCTOR_INSTANCE_DIR/$1
  rm -rf "$repo"
  mkdir -p "$repo/proctor/env" "$repo/proctor/specs"
  cat >"$repo/proctor/proctor.yaml" <<CONFIG
project: imagedriver
requires:
  proctor: "0.28"
manifest: manifest.yaml
drivers:
  status:
    image: $2
    operations: { get: observe }
    policy:
      paths: [/api/overview]
environment:
  up: env/up.sh
  down: env/down.sh
CONFIG
  printf 'specifications:\n  - id: status\n    path: specs/status.yaml\n' >"$repo/proctor/manifest.yaml"
  cat >"$repo/proctor/specs/status.yaml" <<'SPEC'
scenarios:
  - id: IMG-001
    name: the driver in the published image reads the management API, which wants a login
    steps:
      - { id: overview, do: status.get, with: { path: /api/overview }, expect: { equal: { $.status: 401 } } }
SPEC
  cat >"$repo/proctor/env/up.sh" <<'UP'
#!/bin/sh
set -eu
built=$(docker image inspect --format '{{.Id}}' "$(docker inspect --format '{{.Config.Image}}' proctor-drivers-rabbitmq)")
running=$(docker inspect --format '{{.Image}}' proctor-drivers-rabbitmq)
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: local
image: { built_digest: "$built", running_digest: "$running" }
drivers:
  status: { base_url: "http://127.0.0.1:27673" }
YAML
UP
  printf '#!/bin/sh\n' >"$repo/proctor/env/down.sh"
  chmod +x "$repo/proctor/env/up.sh" "$repo/proctor/env/down.sh"
  printf '/proctor/ @owner\n/.github/ @owner\n' >"$repo/CODEOWNERS"
  printf 'base\n' >"$repo/README.md"
  (
    cd "$repo"
    export GIT_AUTHOR_NAME=drivers GIT_AUTHOR_EMAIL=drivers@example.invalid GIT_COMMITTER_NAME=drivers GIT_COMMITTER_EMAIL=drivers@example.invalid GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
    git init -q -b main
    git add -A
    git commit -qm base
    printf 'head\n' >README.md
    git commit -qam head
  )
}

image_repo() {
  repository=127.0.0.1:27000/proctor-drivers/status
  image=$repository:local
  docker compose -f examples/drivers/compose.yaml build driver-image
  tries=0
  until docker push -q "$image" >/dev/null; do
    tries=$((tries + 1))
    [ "$tries" -le 20 ] || { echo "up.sh: can't push $image to the local registry" >&2; exit 1; }
    sleep 0.5
  done
  ref=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$image" | grep "^$repository@sha256:" | head -n 1)
  [ -n "$ref" ] || { echo "up.sh: the pushed image has no digest from the local registry" >&2; exit 1; }
  docker image rm "$image" >/dev/null
  if docker image inspect "$ref" >/dev/null 2>&1; then
    echo "up.sh: $ref is still among Docker's images, so the nested runs wouldn't pull it from the registry" >&2
    exit 1
  fi
  pinned_repo imagerepo "$ref"
  pinned_repo imagemissing "$repository@sha256:0000000000000000000000000000000000000000000000000000000000000000"
}

user=reader redis_user=reader mq_user=proctor:drivers-proctor
case $PROCTOR_INSTANCE_NAME in
drivers-refused-*) user=writer redis_user=writer mq_user=admin:drivers-admin drivers="postgres mysql mariadb mongo cassandra redis mq" ;;
drivers-failures-*)
  redis_user=channel-reader mq_user=publisher:drivers-publisher drivers="mysql mariadb mongo cassandra sqlite redis mq idp desktop sms slow"
  sims
  printf '{"to":"POST /v1/messages","colour":"red"}\n' >>"$PROCTOR_INSTANCE_DIR/sms.jsonl"
  "$sim" grpc --file examples/drivers/failures/environments/sims/slow.yaml --addr 127.0.0.1:30199 </dev/null >>"$PROCTOR_INSTANCE_DIR/slow.log" 2>&1 &
  echo $! >"$PROCTOR_INSTANCE_DIR/slow.pid"
  listening 30199 slow
  ;;
*) drivers="writer mysql mariadb mongo cassandra sqlite redis sentinel mq notes notes_sim idp auth sms_api sms desktop here box nested" && sims && image_repo ;;
esac
{
  printf 'DRIVERS_POSTGRES_DSN=%s\n' "postgres://writer:drivers-writer@127.0.0.1:27432/shop?sslmode=disable"
  printf 'DRIVERS_POSTGRES_FILTERED_DSN=%s\n' "postgres://filtered:drivers-filtered@127.0.0.1:27432/filtered?sslmode=disable"
  printf 'DRIVERS_POSTGRES_FUNCTIONS_DSN=%s\n' "postgres://functions:drivers-functions@127.0.0.1:27432/functions?sslmode=disable"
  printf 'DRIVERS_MYSQL_DSN=%s\n' "$user:drivers-$user@tcp(127.0.0.1:25306)/shop"
  printf 'DRIVERS_MARIADB_DSN=%s\n' "$user:drivers-$user@tcp(127.0.0.1:25307)/shop"
  printf 'DRIVERS_MONGO_URI=%s\n' "mongodb://$user:drivers-$user@127.0.0.1:29017/shop?authSource=shop"
  printf 'DRIVERS_CASSANDRA_PASSWORD=%s\n' "drivers-$user"
  printf 'DRIVERS_REDIS_PASSWORD=%s\n' "drivers-$redis_user"
  printf 'DRIVERS_SENTINEL_PASSWORD=%s\n' drivers-reader
  printf 'DRIVERS_RABBITMQ_URL=%s\n' "amqp://$mq_user@127.0.0.1:27672/%2F"
  printf 'DRIVERS_RABBITMQ_MANAGEMENT_URL=%s\n' 'http://monitor:drivers-monitor@127.0.0.1:27673'
} >"$PROCTOR_ENV_FILE"

binding() {
  case $1 in
  writer) printf '  writer:\n    values: { SQLITE_DB: %s }\n' "'$db'" ;;
  postgres) printf '  postgres: { shop_dsn_env: DRIVERS_POSTGRES_DSN, filtered_dsn_env: DRIVERS_POSTGRES_FILTERED_DSN, functions_dsn_env: DRIVERS_POSTGRES_FUNCTIONS_DSN }\n' ;;
  mysql) printf '  mysql: { shop_dsn_env: DRIVERS_MYSQL_DSN }\n' ;;
  mariadb) printf '  mariadb: { shop_dsn_env: DRIVERS_MARIADB_DSN }\n' ;;
  mongo) printf '  mongo: { shop_uri_env: DRIVERS_MONGO_URI }\n' ;;
  cassandra) printf '  cassandra:\n    hosts: ["127.0.0.1:31042"]\n    datacenter: dc1\n    username: %s\n    password_env: DRIVERS_CASSANDRA_PASSWORD\n' "$user" ;;
  sqlite) printf '  sqlite:\n    databases: { app: %s }\n' "'$db'" ;;
  redis) printf '  redis:\n    address: 127.0.0.1:28379\n    username: %s\n    password_env: DRIVERS_REDIS_PASSWORD\n' "$redis_user" ;;
  sentinel) printf '  sentinel:\n    sentinel: { addresses: ["127.0.0.1:28380"], master: drivers }\n    username: sentinel-reader\n    password_env: DRIVERS_SENTINEL_PASSWORD\n' ;;
  mq) printf '  mq:\n    url_env: DRIVERS_RABBITMQ_URL\n    management_url_env: DRIVERS_RABBITMQ_MANAGEMENT_URL\n' ;;
  notes) printf '  notes: { target: "127.0.0.1:30198", plaintext: true, user_agent: proctor-drivers }\n' ;;
  slow) printf '  slow: { target: "127.0.0.1:30199", plaintext: true, user_agent: proctor-drivers }\n' ;;
  notes_sim) printf '  notes_sim: { endpoint: "http://127.0.0.1:30198" }\n' ;;
  idp) printf '  idp: { endpoint: "http://127.0.0.1:30196" }\n' ;;
  auth) printf '  auth: { base_url: "http://127.0.0.1:30196", user_agent: proctor-drivers }\n' ;;
  sms_api) printf '  sms_api: { base_url: "http://127.0.0.1:30197", user_agent: proctor-drivers }\n' ;;
  desktop) printf '  desktop: { wrapper: [%s, exec, -i, proctor-drivers-desktop] }\n' "$(command -v docker)" ;;
  here) printf '  here: {}\n' ;;
  box) printf '  box: { container: { name: proctor-drivers-postgres, socket: /var/run/docker.sock } }\n' ;;
  nested) printf '  nested: {}\n' ;;
  sms) printf '  sms: { file: %s }\n' "'$PROCTOR_INSTANCE_DIR/sms.jsonl'" ;;
  esac
}
{
  printf 'environment: local\ndrivers:\n'
  for d in $drivers; do binding "$d"; done
} >"$PROCTOR_INSTANCE_DIR/binding.yaml"
