# Environments

The [environment scripts](parallel-instances.md#start-the-environment-from-proctor) `prepare`, `up` and `down` start and stop what a suite runs against. They are programs of your own, usually a few lines of POSIX `sh`: Proctor gives them the instance's number, name and folder and a file for credentials (the [variables](parallel-instances.md#start-the-environment-from-proctor)), and reads the binding `up` writes. This page shows a pair of scripts and what most environments need beyond it. [`examples/environment/`](../../examples/environment/README.md) is a whole environment: a local AWS emulator with a table, and a stand-in service, on one instance or two.

Proctor runs each script as a program, so it must start with `#!`, such as `#!/bin/sh`, and be executable: `chmod +x proctor/env/*.sh`, and commit the mode, which Git keeps (`git update-index --chmod=+x FILE` sets it where the file system can't). Validation refuses a script that isn't (ENV-01).

Every local `proctor run` and `proctor mutate` starts the environment with these scripts. [`proctor init`](../reference/cli.md) writes a pair to start from: `proctor/env/up.sh` starts nothing and writes the binding for an application already running at its `--base-url`, and `proctor/env/down.sh` does nothing. That is enough to check an application you start yourself; when each run should start its own, and before a CI job or `proctor mutate` can use them, make them start and stop it, as the pair below does.

While you write the scripts or the specifications, start the environment with `proctor env up`, so a failing scenario leaves it up to look at, validate and run against it with `proctor validate --reuse-instance N` and `proctor run --reuse-instance N` as often as needed, and stop it with `proctor env down`; the scripts run exactly as `proctor run` runs them, with nothing to set by hand ([Keep an environment up](parallel-instances.md#keep-an-environment-up)). A CI job starts the environment the same way, from the base commit's scripts, with [`--base-environment`](ci-github.md#the-environment-from-the-base-commit).

## A pair of scripts

`up` starts the application and its database as a Compose project of the instance's own, on ports of its own, and writes the binding:

```sh
#!/bin/sh
set -eu
umask 077

missing=
for tool in docker curl; do
  command -v "$tool" >/dev/null || missing="$missing $tool"
done
[ -z "$missing" ] || { echo "up.sh needs these on PATH:$missing" >&2; exit 1; }

port() { echo $((20000 + (PROCTOR_INSTANCE - 1) * 100 + $1)); }
q() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/''/g")"; }

APP_PORT=$(port 0)
DB_PASSWORD=$(od -An -tx1 -N24 /dev/urandom | tr -d ' \n')
export APP_PORT DB_PASSWORD
printf 'MYAPP_DB_PASSWORD=%s\n' "$DB_PASSWORD" >>"$PROCTOR_ENV_FILE"

docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file proctor/environments/compose.yaml \
  up --detach --wait --wait-timeout 120

cat >"$PROCTOR_INSTANCE_DIR/binding.yaml.part" <<YAML
environment: $(q "$PROCTOR_INSTANCE_NAME")
drivers:
  api: { base_url: "http://127.0.0.1:$APP_PORT", user_agent: proctor/1 }
YAML
mv -f "$PROCTOR_INSTANCE_DIR/binding.yaml.part" "$PROCTOR_INSTANCE_DIR/binding.yaml"
```

```sh
#!/bin/sh
set -eu
APP_PORT=$((20000 + (PROCTOR_INSTANCE - 1) * 100)) DB_PASSWORD=unused \
  docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file proctor/environments/compose.yaml \
  down --volumes --remove-orphans
```

- **Names and ports.** Everything two instances could share is derived from `PROCTOR_INSTANCE` or `PROCTOR_INSTANCE_NAME`: the Compose project, so a docker driver's `scope` can name it ([Give each instance its own state](parallel-instances.md#give-each-instance-its-own-state)), and the ports, 100 per instance from 20000, so instance 1 has 20000 to 20099 and instance 2 20100 to 20199. Move the base when another project on the machine uses that range. `down` derives the same names, so it needs no record of what `up` did; it sets every variable the Compose file requires, with any value, since `down` only reads the project's name and services.
- **`down` always runs.** Proctor runs `down` whenever `up` was started, also after `up` failed halfway, and runs it again with the same folder when an earlier run was killed before its `down` ([Start the environment from Proctor](parallel-instances.md#start-the-environment-from-proctor)), so it must succeed when nothing, or only part, is up: `docker compose down` on a project that doesn't exist does. Containers aren't in the process group Proctor stops after `down`, so `down` must stop them itself.
- **Credentials.** `PROCTOR_ENV_FILE` takes `NAME=value` lines: the value as it is, with no quoting, since Proctor takes everything after the first `=`, and no line break. Proctor hides every value of the file in the lines of the scripts' logs it shows and in the report, so write a secret there before anything can print it, as `up` writes the database's password before Compose starts; the binding names such a variable with `<key>_env`. A value that isn't secret, such as a path, goes into the binding as plain text.
- **The binding.** It is YAML, so `q` quotes a value from outside the script as a single-quoted scalar, doubling each `'`; a value with a line break has no place in it. Write the binding whole under another name and rename it into place, so a reader never sees half of it; `umask 077` keeps it, like every file the script makes, to its owner.
- **Tools.** Check every tool the scripts need first and name all the missing ones at once, as `up` does, so a machine short of three tools learns it in one run. On macOS, a script that Proctor runs from an editor or an agent can get a shorter `PATH` than a terminal, without `/Applications/Docker.app/Contents/Resources/bin`, where Docker Desktop keeps `docker`: add it to `PATH` in the script when `docker` isn't found.
- Keep a Compose file, a sim's route file and any other YAML the scripts read under `proctor/environments/` (INT-05).

## Processes on the host

A program `up` starts on the host, such as the application itself or a sim, runs in the background, with standard input from `/dev/null` and its output in a log of the instance's folder; `up` records its process ID there for `down`:

```sh
proctor-sim http --file proctor/environments/sims/payments.yaml --addr "127.0.0.1:$(port 1)" \
  </dev/null >>"$PROCTOR_INSTANCE_DIR/payments.log" 2>&1 &
echo $! >"$PROCTOR_INSTANCE_DIR/payments.pid"
```

```sh
pidfile=$PROCTOR_INSTANCE_DIR/payments.pid
if [ -f "$pidfile" ]; then
  pid=$(cat "$pidfile")
  if ps -p "$pid" -o args= 2>/dev/null | grep -q 'proctor-sim http'; then
    kill "$pid"
  fi
  rm -f "$pidfile"
fi
```

`down` checks that the process ID still belongs to the program before it stops it, since the number can belong to another program by then, such as after the machine restarted. Under `proctor run`, a program started with `&` stays in the process group Proctor holds for the instance, and Proctor stops whatever of it `down` leaves, naming it in the report's `left_running`; after `proctor env up`, Proctor has let the group go, so `down` must stop it ([Keep an environment up](parallel-instances.md#keep-an-environment-up)). A program that starts children of its own needs a process group of its own for `down` to stop them all: start it with `setsid PROGRAM...` on Linux, or `perl -e 'setpgrp(0, 0); exec @ARGV' PROGRAM...` on macOS, which has no `setsid`, and stop the group with `kill -TERM -- "-$pid"`.

## Waiting until it answers

`up` returns only when what it started is ready, or the first scenario fails against a half-started application. `docker compose up --wait` waits until every service with a health check is healthy, so give every long-running service one that passes only once it serves: the [MongoDB](#mongodb) and [Cassandra](#cassandra) checks below show how a check can pass too early. For a program on the host, try until it answers, with a deadline:

```sh
tries=0
until curl -fs --noproxy '*' -o /dev/null --max-time 2 "http://127.0.0.1:$(port 1)/healthz"; do
  tries=$((tries + 1))
  if [ "$tries" -ge 30 ]; then
    echo "payments didn't answer within 30 s; its log:" >&2
    tail -n 20 "$PROCTOR_INSTANCE_DIR/payments.log" >&2
    exit 1
  fi
  sleep 1
done
```

## Services in Compose

An application that keeps running, such as an API or a worker, can run as a service of the instance's Compose project beside its databases; one that runs once and exits is a [one-shot job](#one-shot-jobs) instead. For the binding's `app_logs.file` ([Application logs](specifications.md#application-logs)), follow the service's log into the instance's folder as a [process on the host](#processes-on-the-host):

```sh
docker compose --project-name "$PROCTOR_INSTANCE_NAME" logs --follow --no-color --no-log-prefix worker \
  </dev/null >"$PROCTOR_INSTANCE_DIR/worker.log" 2>&1 &
echo $! >"$PROCTOR_INSTANCE_DIR/worker-log.pid"
```

The file gets the service's two streams from its first line on, each as the service wrote it, without Compose's prefix or colors, so nothing written while it started is lost, and it stops growing when the service stops.

## Workers

A worker consumes messages and has no port to wait on: start it on the host or as a service, and give the binding its log as `app_logs.file`.

- **Ready.** The broker drivers' ready checks wait for the broker and its topics or queues, not for the application's consumer, except the kafka driver's for each group of its policy's `ready_groups` ([Consumer groups](../reference/drivers/brokers.md#consumer-groups)). Otherwise wait in `up` for the line the worker writes once it consumes, such as after its consumer group has joined, with a loop like [the one above](#waiting-until-it-answers) around `grep -q '"msg":"consumer started"' "$PROCTOR_INSTANCE_DIR/worker.log"`. A line it writes as it starts, before it subscribes, doesn't do: the first scenario's message then waits for the group to join, and can outlast the step's window.
- **A message it must ignore.** A check that something didn't happen, such as `never`, a short `consistently` or a count of 0 rows, passes before the worker has even read a message it should drop, and the line the worker logs when it drops it can land in the next scenario's log window. Make the scenario wait until the worker has handled that message: send a valid marker message after it, on the same partition (the same key) or queue, and wait for the marker's effect, such as its row, before the absence check. A worker that reads in order has handled the earlier message by then. Where a broker driver can read how far the application's consumer has got, waiting for that does the same without a marker: `kafka.group_offsets` until `lag: 0` ([Consumer groups](../reference/drivers/brokers.md#consumer-groups)), or `rabbitmq.queue` until `messages: 0` ([Queue depth](../reference/drivers/brokers.md#queue-depth)).
- **A worker on RabbitMQ's default exchange**, consuming a queue the application publishes to by its name, is started by a publish to that queue, and what it consumes is seen through the firehose ([The default exchange and the firehose](../reference/drivers/brokers.md#the-default-exchange-and-the-firehose)); `up` turns the firehose on.
- **Kafka.** Create every topic the application uses in `up`, and run the broker with `auto.create.topics.enable=false`, as many production clusters are set, so a topic `up` didn't create fails where it is used instead of appearing with the broker's defaults. `group.initial.rebalance.delay.ms=0` lets a consumer group's first member join without the broker's usual 3-second wait.

## One-shot jobs

An application that runs once and exits, such as a nightly invoice run, an import or a report, is a service of the instance's Compose project that the [compose driver](../reference/drivers/programs.md#compose-jobs) runs once per step, checked by its exit code, what it printed and what it changed. Give the service a Compose profile of its own, such as `profiles: [jobs]`, so `up --wait` doesn't start it with the rest: it fails on a container that exits, and the driver runs a service whatever its profile. `up` writes into the binding the project, the files it started it with, the variables they interpolate, and the job's image ID, and the binding's `app_logs.file` receives the job's stderr:

```yaml
# proctor/proctor.yaml
app_logs: {}
drivers:
  jobs:
    official: compose
    policy:
      jobs:
        invoices: { service: invoices, kind: act, targets: [invoices], extra_args: 1, timeout: 1m }
```

```sh
# in up, with q from A pair of scripts
envdir=$(cd "$(dirname "$0")/../environments" && pwd)
export APP_IMAGE APP_PORT
docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file "$envdir/compose.yaml" up --detach --wait
log=$PROCTOR_INSTANCE_DIR/app.log
: >"$log"
built=$(docker image inspect --format '{{.Id}}' "$APP_IMAGE")
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml.part" <<YAML
environment: $(q "$PROCTOR_INSTANCE_NAME")
app_logs: { file: $(q "$log") }
images:
  invoices: { built_digest: "$built" }
drivers:
  jobs:
    project: $(q "$PROCTOR_INSTANCE_NAME")
    files: [$(q "$envdir/compose.yaml")]
    values: { APP_IMAGE: $(q "$APP_IMAGE"), APP_PORT: "$APP_PORT" }
YAML
mv -f "$PROCTOR_INSTANCE_DIR/binding.yaml.part" "$PROCTOR_INSTANCE_DIR/binding.yaml"
```

```yaml
- id: invoices
  do: jobs.run
  with: { job: invoices, args: ["${run.id}"] }
  expect: { equal: { $.exit_code: 3, $.stdout_json.sent: 2, $.stdout_json.failed: 1 } }
```

The job's `timeout` bounds the whole job and can't be longer than `time_limits.max_call` (TIME-13). Like any act, the step needs a later state check (EXE-07), such as a read of what the job wrote, through a relation when another driver reads it. The same specification runs in [authoritative mode](ci-github.md#a-suite-with-one-shot-jobs), where the service must keep to what the driver allows (COMPOSE-03) and the image must be pinned (REP-11).

A job may bind no host folder, read-only or not, and no file but a read-only regular one (COMPOSE-03), since a folder can hold Docker's socket. Give it the files it reads in a named volume instead, filled once by a `setup` service that `up` runs, which isn't a job and may bind the folder, and mount the volume read-only in the job's service; the volume belongs to the instance's project, so each instance has its own:

```yaml
# proctor/environments/compose.yaml
volumes:
  config-sets: {}
services:
  setup:
    image: docker.io/library/alpine:3.22@sha256:<digest>
    profiles: [setup]
    volumes:
      - ./config-sets:/src:ro
      - config-sets:/dst
    command: ["sh", "-c", "cp -R /src/. /dst/"]
  invoices:
    image: ${APP_IMAGE:?}
    profiles: [jobs]
    volumes:
      - config-sets:/etc/invoices:ro
```

```sh
# in up, after docker compose up
docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file "$envdir/compose.yaml" run --rm --no-deps setup >/dev/null
```

What a job writes stays in its container; the driver copies the files and folders its `outputs` list into the binding's `outputs_dir` once it exits, for the fs driver to read ([Job outputs](../reference/drivers/programs.md#job-outputs)). A job that must overlap other steps, such as a second run that a lock should keep out while the first holds it, is [started](../reference/drivers/programs.md#started-jobs) with `start: true` instead of run.

## SQLite files

An SQLite database is a file, so `up` has nothing to start for it: give each instance its own file under `$PROCTOR_INSTANCE_DIR` (the sqlite driver refuses a file inside the repository), let the application create it, and write its path into the binding. [SQLite checks](../reference/drivers/databases.md#sqlite-checks) says how the application and the driver share the file.

## A local AWS emulator

The dynamodb and sqs drivers, and an application under test, run against a local emulator, never real AWS. [Moto](https://github.com/getmoto/moto)'s server is maintained, Apache-2.0 licensed, needs no account or token to start, and serves DynamoDB, SQS, SES, KMS, S3, STS and most other services on one port, for amd64 and arm64; LocalStack requires an account's auth token to start since its 2026.03.0 release. Pin the image by digest, publish it on `127.0.0.1` only, and give it the account `000000000000`, which no real AWS account has:

```yaml
# proctor/environments/aws.compose.yaml
services:
  moto:
    image: motoserver/moto:5.2.6@sha256:344e076f31ad1f5ff1ec4492f741e7d42911d1c7a1ef9b1590f56c340b968513
    environment: { MOTO_ACCOUNT_ID: "000000000000", MOTO_PORT: "5000" }
    ports: ["127.0.0.1:${EMULATOR_PORT:?}:5000"]
    healthcheck:
      test: ["CMD", "curl", "-fsS", "-o", "/dev/null", "http://127.0.0.1:5000/moto-api/"]
      interval: 1s
      retries: 60
```

Before `up` sends the emulator anything, it makes reaching real AWS by mistake fail closed: it drops every `AWS_*` variable it was given, a profile, a session token or a role among them, sends every request to the emulator with keys that real AWS refuses, reads no configuration or credentials file and no instance role, and stops unless the endpoint answers for the emulator's account:

```sh
for v in $(env | sed -n 's/^\(AWS_[A-Za-z0-9_]*\)=.*/\1/p'); do unset "$v"; done
export AWS_ENDPOINT_URL="http://127.0.0.1:$EMULATOR_PORT" AWS_REGION=us-east-1 AWS_DEFAULT_REGION=us-east-1 \
  AWS_ACCESS_KEY_ID=emulatorlocal AWS_SECRET_ACCESS_KEY=emulator-local-not-a-secret \
  AWS_CONFIG_FILE=/dev/null AWS_SHARED_CREDENTIALS_FILE=/dev/null AWS_EC2_METADATA_DISABLED=true
sign="AWS4-HMAC-SHA256 Credential=$AWS_ACCESS_KEY_ID/20000101/$AWS_REGION/sts/aws4_request, SignedHeaders=host, Signature=0"
account=$(curl -sS --noproxy '*' --max-time 10 -H "Authorization: $sign" \
  --data 'Action=GetCallerIdentity&Version=2011-06-15' "$AWS_ENDPOINT_URL/" |
  sed -n 's:.*<Account>\([0-9]*\)</Account>.*:\1:p') || account=
if [ "$account" != 000000000000 ]; then
  echo "$AWS_ENDPOINT_URL answered for account '$account', not the emulator's 000000000000; nothing more is sent to it" >&2
  exit 1
fi
```

The request's placeholder signature is one only an emulator accepts. After the check, `up` makes tables and queues with the AWS CLI, which `AWS_ENDPOINT_URL` sends to the emulator, or with `curl` and the same placeholder signature, as the example's `up` does. What runs outside the script needs the same settings: give an application in Compose `AWS_ENDPOINT_URL: http://moto:5000` with the dummy keys, and the dynamodb and sqs drivers the endpoint in the binding and the keys through `PROCTOR_ENV_FILE`. An SDK too old for `AWS_ENDPOINT_URL` ignores it and sends to AWS with the dummy keys, which AWS refuses; configure its endpoint in the application.

## Memory for JVM servers

Kafka and Cassandra run on the JVM, which sizes its heap from the memory it sees: on Docker Desktop, the whole VM's. Give each a heap and a memory limit, so two instances fit beside each other and a server isn't killed for memory halfway through a run:

| Server | Heap | `mem_limit` | Notes |
|---|---|---|---|
| Kafka 4, one node in KRaft mode | `KAFKA_HEAP_OPTS: -Xmx384m -Xms384m` | `1g` | Uses about 400 MB, and starts in 10 to 20 s |
| Cassandra 5 | `MAX_HEAP_SIZE: 512M`, `HEAP_NEWSIZE: 128M` | `1400m` | Uses about 1.2 GB, so `1200m` is too tight; starts in 30 s to 2 min, so give `docker compose up --wait` a `--wait-timeout` above 120 |

Docker Desktop's memory setting must hold every instance's servers at once: Cassandra, Kafka and a MySQL with a small buffer pool take about 2 GB per instance, before the application's own.

## A read-only database role

Each database driver reads as a user or role that can only read what `proctor.yaml` declares, never as the application, and refuses one that can do more before the first scenario (DB-04, MONGO-05). `up` makes that user once the application has made its tables, such as after its migrations ran or it answered, since a grant names a table:

- Make up its password in `up`, `od -An -tx1 -N24 /dev/urandom | tr -d ' \n'`, and write it to `PROCTOR_ENV_FILE` before the database's client sees it, so Proctor hides it in what it shows of `up`'s log, whatever the client prints. The DSN or URI the binding names goes there too.
- Run the database's own client in its container, `docker compose --project-name "$PROCTOR_INSTANCE_NAME" exec -T db psql`, and give it the statements, and any password, on standard input or in its environment, never as an argument, which other users of the machine can see in the process list.
- A user belongs to the whole server, so instances that share one server need one each, such as `proctor_reader_$PROCTOR_INSTANCE`, or each instance would change the others' password. A server of the instance's own, started afresh by each `up`, needs no more than the `CREATE` below.
- `validate --reuse-instance N` doesn't log in, so only `run` shows whether the user passes.

### PostgreSQL

The [postgres driver](../reference/drivers/databases.md#postgresql-checks) reads with a role that can only read the tables `proctor.yaml` declares:

```sh
docker compose --project-name "$PROCTOR_INSTANCE_NAME" exec -T db psql -U postgres -d app -v ON_ERROR_STOP=1 -q <<SQL
CREATE ROLE proctor_reader LOGIN PASSWORD '$reader_pw' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
GRANT CONNECT ON DATABASE app TO proctor_reader;
GRANT USAGE ON SCHEMA public TO proctor_reader;
GRANT SELECT ON public.orders, public.customers TO proctor_reader;
SQL
```

- PostgreSQL 14 and older let every role `CREATE` in `public`, which DB-04 refuses: add `REVOKE CREATE ON SCHEMA public FROM PUBLIC;`.
- The role logs in with a password, so `pg_hba.conf` must let it: the `postgres` image's default line, `host all all all scram-sha-256`, does. A server with a stricter file needs a line for it above any that rejects it, such as `hostssl app proctor_reader 0.0.0.0/0 scram-sha-256` (`host` without TLS), and `SELECT pg_reload_conf()`.

### MySQL and MariaDB

The [mysql driver](../reference/drivers/databases.md#mysql-checks) reads with a user that holds `SELECT` on the declared tables and nothing else; that page shows the statements. Run the client as `root` with its password in `MYSQL_PWD`, never in an argument: `MYSQL_PWD=$root_pw docker compose --project-name "$PROCTOR_INSTANCE_NAME" exec -T -e MYSQL_PWD db mysql -uroot`, and the `mariadb` image's client is `mariadb`.

- The user's host is `'%'`, since the driver connects from outside the database's container, through the Docker network's gateway, never as `localhost`.
- DB-04 also refuses an anonymous account, which a login could be taken for, MySQL's `mandatory_roles` when it isn't empty, and on MariaDB 10.11 and later any grant to `PUBLIC`, which every account holds (`SHOW GRANTS FOR PUBLIC`).

### MongoDB

The [mongodb driver](../reference/drivers/databases.md#mongodb-checks) reads with a user that can only `find` in the declared collections; that page shows the role and the user, which `up` makes by giving mongosh in the container a script on standard input that first logs in as the root user, `db.getSiblingDB("admin").auth("root", "<password>")`, and gives `createUser` the made-up password as `pwd`. The URI's `authSource` is the user's database, such as `mongodb://proctor_reader:<password>@127.0.0.1:<port>/shop?authSource=shop`.

The `mongo` image's first start runs a temporary server, listening on `127.0.0.1` inside the container, to make the root user, then restarts it with access control. A health check that pings `127.0.0.1` passes against the temporary server, before the root user exists, so `up --wait` returns while logging in still fails. Ping the container's own address, where only the final server listens:

```yaml
healthcheck:
  test: ["CMD-SHELL", "mongosh --quiet --host \"$$(hostname -i)\" --eval 'db.adminCommand(\"ping\").ok' | grep -qx 1"]
  interval: 1s
  retries: 120
```

### Cassandra

The [cassandra driver](../reference/drivers/databases.md#the-cassandra-binding-and-role) reads with a role that is no superuser and can only read the declared tables, and refuses a cluster that lets clients in without a password or keeps no permissions (DB-04): the `cassandra` image does both until told otherwise. Turn on `PasswordAuthenticator` and `CassandraAuthorizer` in the service's command, size its memory ([Memory for JVM servers](#memory-for-jvm-servers)), and check its health by logging in:

```yaml
services:
  cassandra:
    image: cassandra:5.0
    entrypoint: ["sh", "-c"]
    command:
      - >-
        sed -i -e 's/^authenticator:.*/authenticator: PasswordAuthenticator/'
        -e 's/^authorizer:.*/authorizer: CassandraAuthorizer/' /etc/cassandra/cassandra.yaml &&
        exec docker-entrypoint.sh cassandra -f
    environment:
      MAX_HEAP_SIZE: 512M
      HEAP_NEWSIZE: 128M
      CASSANDRA_NUM_TOKENS: "1"
    mem_limit: 1400m
    ports: ["127.0.0.1:${CASSANDRA_PORT:?}:9042"]
    healthcheck:
      test: ["CMD-SHELL", "printf 'cassandra\\nSELECT release_version FROM system.local;\\n' | cqlsh -u cassandra >/dev/null 2>&1"]
      interval: 2s
      timeout: 15s
      retries: 90
```

- The node makes its built-in superuser, `cassandra` with the password `cassandra`, some seconds after it accepts connections, so a check that logs in as it passes only once logging in works; cqlsh reads the password from standard input, where it asks for it. Keep such a node on `127.0.0.1`. The application must now log in too, as a role of its own, such as through gocql's `PasswordAuthenticator`; an application written for a cluster without authentication needs that added.
- `up` gives cqlsh, `cqlsh -u cassandra`, the password and then the role's statements, which [the driver's page](../reference/drivers/databases.md#the-cassandra-binding-and-role) shows, on standard input. Cassandra caches roles and credentials, for 2 s by default, so the role's first login can fail for a moment: try it again for a few seconds before giving up.

## Watching a subprocess

`proctor-spy` shows how the application starts another program, such as a command-line tool it bundles or an agent it runs, without changing that program: the arguments it gets, the names of its environment variables, and whether a secret reached it. It is a small static program, in every release archive beside `proctor` and built by `scripts/build.sh`; the Linux archives' copy runs in a container from a Mac too, and `proctor sims download --platform linux/<arch> DIR` writes it ([Simulators in containers](../reference/drivers/fakes.md#simulators-in-containers) says how, and how to cross-build it). It runs inside the environment, in front of the real program, and a fake of mode `spy` reads what it wrote ([Programs the application starts](../reference/drivers/fakes.md#programs-the-application-starts) lists the record's fields):

```sh
PROCTOR_SPY_FILE=/spy/records.jsonl PROCTOR_SPY_SECRETS=/run/proctor-spy/secrets.env proctor-spy -- /usr/local/bin/vendor-cli sync --verbose
```

It appends one JSON line for the run to the file `PROCTOR_SPY_FILE` names, under a lock and in one write, so runs started at once never mix their lines, then replaces itself with the program (`execve`): the program has the same process, standard streams, environment and signals, and its exit code is the caller's. Started under another name, such as a copy named `vendor-cli`, it runs `$PROCTOR_SPY_REAL_DIR/vendor-cli` with its arguments the same way, with the name it was started by as the program's `argv[0]`.

- `PROCTOR_SPY_SECRETS` names a file of `NAME=VALUE` lines, the format of `PROCTOR_ENV_FILE`, with blank lines and lines starting with `#` skipped; mount it read-only. A value shorter than 8 bytes is refused, since it would be found where it isn't, and the file's values are never written or shown: the record names each secret it found and where, and writes `[redacted]` for its value in the arguments.
- It makes the file when it isn't there, and its folder, with mode 0700, when the folder's parent exists, so a mistyped path fails instead of making a tree somewhere else.
- Write one file either from containers or from the host, never both: on Docker Desktop's bind mounts the lock keeps whole the lines written from one side, but lines written from the host and a container at once can mix. A mixed line reads as FAKE-04, never as a record.
- Anything that keeps it from appending its record (`PROCTOR_SPY_FILE` unset or not an absolute path, a missing folder whose parent is missing too, a file that isn't a regular file or that it can't write, a malformed secrets file) stops it before the program starts, with a `proctor-spy: ...` line on standard error and exit 127 (126 for a program it can't run), so a program never runs unrecorded. Give the container's user a folder it can write, and the host a way to read it, such as a bind mount.
- It refuses to run itself, such as `PROCTOR_SPY_REAL_DIR` pointing at the folder it was mounted into.

To put it in front of a program the application finds on `PATH`, give the application a folder first on its `PATH` holding a copy of `proctor-spy` named like the program, and `PROCTOR_SPY_REAL_DIR` the folder of the real one. For a program the application runs by its absolute path, such as one bundled in its image, copy the real program out of the image, and mount it beside the spy, which takes its place; `up` also makes the record file, empty:

```sh
docker create --name myapp-spy-copy myapp:test >/dev/null
docker cp myapp-spy-copy:/usr/local/bin/vendor-cli "$PROCTOR_INSTANCE_DIR/real/vendor-cli"
docker rm myapp-spy-copy >/dev/null
mkdir -p "$PROCTOR_INSTANCE_DIR/spy"
: >"$PROCTOR_INSTANCE_DIR/spy/records.jsonl"
```

```yaml
# proctor/environments/compose.spy.yaml, used by local runs only
services:
  app:
    environment:
      PROCTOR_SPY_FILE: /spy/records.jsonl
      PROCTOR_SPY_SECRETS: /run/proctor-spy/secrets.env
      PROCTOR_SPY_REAL_DIR: /opt/proctor-spy/real
    volumes:
      - ./.proctor-sims/proctor-spy:/usr/local/bin/vendor-cli:ro
      - ${PROCTOR_INSTANCE_DIR:?}/real:/opt/proctor-spy/real:ro
      - ${PROCTOR_INSTANCE_DIR:?}/spy:/spy
      - ${PROCTOR_INSTANCE_DIR:?}/spy-secrets.env:/run/proctor-spy/secrets.env:ro
```

Declare `vendor: { official: fake, policy: { mode: spy } }` in `proctor.yaml`, and give it the file on the host in the binding, `vendor: { file: <instance folder>/spy/records.jsonl }`. A scenario marks where it starts and reads the runs since, as for any [fake](../reference/drivers/fakes.md#reading-what-a-fake-received), such as `where: { "$.argv[1]": sync }` with `"$.entries[0].secret_hits"` expected to be `[]` and `"$.entries[0].secrets_checked"` the number of secrets. `secret_hits` and `secret_places` hold names and places, never a value, so a failure shows them, such as `got ["DB_PASSWORD"]`, instead of `[redacted]`: their field names end in `hits` and `places`, which [aren't sensitive names](../security-model.md#what-proctor-enforces), and each place's `name` and `place` are fields of their own, so a secret named like `VENDOR_API_KEY` doesn't hide the place it reached.

The spy changes what runs in the container, so in front of a program the application's long-running services run, use it only in local runs, never in the environment an [authoritative run](ci-github.md) checks. A bind mount leaves the image's digest alone: authoritative mode's check that the binding's `built_digest` equals its `running_digest` (REP-11) still passes, while the container runs a program the image doesn't hold. A spy built into an image of its own changes the running digest instead, and REP-11 refuses the run (exit 4).

A [one-shot job](#one-shot-jobs) the compose driver runs can't bind the spy's folder, which is writable (COMPOSE-03), so the spy writes into the job's own container and the driver copies its file out with the job's [`outputs`](../reference/drivers/programs.md#job-outputs). Mount `proctor-spy` and the secrets file as read-only files, which a job may have; point `PROCTOR_SPY_REAL_DIR` at the folder the real program has in the image, when the spy takes a name found earlier on `PATH`, or mount a copy of the real program as a read-only file; and point `PROCTOR_SPY_FILE` at a file in a folder of the container's own files the job's user can write, such as `/tmp/spy/records.jsonl`, which the spy makes, not on a tmpfs, which is gone when the job exits. Each run is a new container, so the file holds only that run's records:

```yaml
# proctor/environments/compose.yaml: the job's service
  invoices:
    image: ${APP_IMAGE:?}
    profiles: [jobs]
    environment:
      PROCTOR_SPY_FILE: /tmp/spy/records.jsonl
      PROCTOR_SPY_REAL_DIR: /usr/bin
      PROCTOR_SPY_SECRETS: /run/proctor-spy/secrets.env
    volumes:
      - ./.proctor-sims/proctor-spy:/usr/local/bin/vendor-cli:ro
      - ${PROCTOR_INSTANCE_DIR:?}/spy-secrets.env:/run/proctor-spy/secrets.env:ro
```

```yaml
# proctor/proctor.yaml
drivers:
  jobs:
    official: compose
    policy:
      jobs:
        invoices: { service: invoices, kind: act, targets: [invoices], outputs: [/tmp/spy] }
  vendor: { official: fake, policy: { mode: spy } }
```

The fake's binding is `folder`, the compose binding's `outputs_dir`, and each read names the run's file under it ([Reading a JSONL file](../reference/drivers/fakes.md#reading-a-jsonl-file)):

```yaml
- id: invoices
  do: jobs.run
  with: { job: invoices }
  expect: { equal: { $.exit_code: 0, "$.outputs[0].exists": true } }
  save: { out: $.outputs_folder }
- id: ran
  do: vendor.received
  with: { file: "${out}/tmp/spy/records.jsonl", where: { "$.argv[1]": sync } }
  expect: { equal: { $.count: 1, "$.entries[0].secret_hits": [] } }
```

This works in an authoritative run too: the base commit's Compose files mount the spy, the report's `proof job_container` names every file mounted into the job, and the driver, not the tested commit, copies the file out. The records are written inside the container the tested image runs in, though, so the job's own code could write or change one there: a record shows what the spy saw only as far as the tested program leaves the file alone.
