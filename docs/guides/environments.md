# Environments

The [environment scripts](parallel-instances.md#start-the-environment-from-proctor) `prepare`, `up` and `down` start and stop what a suite runs against. Most of what they do is the same in every project: start a server and stop it again, its children included; wait until it answers; write credentials to `PROCTOR_ENV_FILE` and the binding without leaking them; give each instance its own ports and folders; start a local AWS emulator or a Redis with Sentinel. The environment kit does these, so a script holds only what is particular to the project. [`examples/environment/`](../../examples/environment/README.md) is a whole environment built with it.

The kit is part of each build of Proctor: a POSIX `sh` library, `proctor-env.sh`, and two Compose recipes, `aws.compose.yaml` and `redis.compose.yaml`, with their images pinned by digest.

## Get the kit

`proctor run` and `proctor mutate` write the kit of the running build into a folder of the checkout's own (`kit-<hash>` beside `shared/`, see [Parallel instances](parallel-instances.md#start-the-environment-from-proctor)) and give its path to `prepare`, `up` and `down` as `PROCTOR_KIT_DIR`. A script sources the library from there:

```sh
#!/bin/sh
set -eu
. "${PROCTOR_KIT_DIR:?run this from proctor run}/proctor-env.sh"
```

So the library and the recipes are always the ones of the `proctor` that runs the scripts: there is no copy in the repository to fall behind, and upgrading Proctor upgrades the kit. Pin the kit by pinning Proctor, the way [Requirements](install.md#requirements) pins any feature: list `environment.kit` in `requires.features`, and set `requires.proctor` to the release your scripts were written against. `proctor_kit_version` prints the version of the build the kit came from.

To run a script yourself, such as an `up` that starts the environment for `proctor run --binding` or for the trusted job in [authoritative mode](ci-github.md), write the kit with `proctor kit DIR`, which prints the folder's absolute path, and set the variables Proctor would set:

```sh
export PROCTOR_KIT_DIR="$(proctor kit "$HOME/.cache/myapp-kit")"
export PROCTOR_INSTANCE=1 PROCTOR_INSTANCE_NAME=myapp-1
export PROCTOR_INSTANCE_DIR="$(mktemp -d)" PROCTOR_ENV_FILE="$(mktemp)"
sh proctor/env/up.sh
proctor run --binding "$PROCTOR_INSTANCE_DIR/binding.yaml" --env-file "$PROCTOR_ENV_FILE"
sh proctor/env/down.sh
```

`proctor kit` makes the folder (mode 0700) when it is missing and replaces the kit's files in it, never through a symbolic link.

## A pair of scripts

```sh
#!/bin/sh
set -eu
. "${PROCTOR_KIT_DIR:?run this from proctor run}/proctor-env.sh"

app_port=$(proctor_port 0)
aws_port=$(proctor_port 1)

proctor_aws_up "$aws_port" eu-west-1
proctor_start app ./bin/myapp --listen "127.0.0.1:$app_port"
proctor_wait_http "http://127.0.0.1:$app_port/readyz" 60 app

proctor_env MYAPP_AWS_KEY "$AWS_ACCESS_KEY_ID"
proctor_env MYAPP_AWS_SECRET "$AWS_SECRET_ACCESS_KEY"
api=$(proctor_yaml "http://127.0.0.1:$app_port")
aws=$(proctor_yaml "$AWS_ENDPOINT_URL")
proctor_write "$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: myapp-$PROCTOR_INSTANCE
drivers:
  api: { base_url: $api, user_agent: proctor/1 }
  table: { endpoint: $aws, region: eu-west-1, access_key_env: MYAPP_AWS_KEY, secret_key_env: MYAPP_AWS_SECRET }
YAML
```

```sh
#!/bin/sh
set -eu
. "${PROCTOR_KIT_DIR:?run this from proctor run}/proctor-env.sh"

proctor_stop_all
```

- Run the scripts with `set -eu`. A function that fails prints one line, `proctor kit: ...`, on stderr, which goes to the script's log, and exits the script with status 1. A function whose result you take with `$(...)`, such as `proctor_port` or `proctor_yaml`, can only exit its own subshell: assign its result to a variable on a line of its own, as above, so `set -e` stops the script when it fails.
- `down` needs no list of what `up` started: the kit records each process and Compose project in `$PROCTOR_INSTANCE_DIR/.proctor-kit/`, and `proctor_stop_all` stops them all, newest first. Proctor runs `down` whenever `up` was started, also after `up` failed halfway, and runs it again with the same folder when an earlier run was killed before its `down` ([Parallel instances](parallel-instances.md#start-the-environment-from-proctor)), so a server left by a killed run is stopped before the next one starts. Don't empty `$PROCTOR_INSTANCE_DIR` in `up` or `down` while the kit has something running, or `down` can't find it.
- Every function name starting with `proctor_` or `_proctor_`, and every variable starting with `_proctor_`, belongs to the kit.

## Processes

`proctor_start NAME PROGRAM [ARGUMENTS...]` starts a program in the background, in a process group of its own, with standard input from `/dev/null` and its output appended to `$PROCTOR_INSTANCE_DIR/logs/NAME.log` (mode 0600). `NAME` is lower-case letters, digits, `_` and `-`, once per instance. The program gets the script's exported variables, so one started after `proctor_aws_use` reaches only the emulator. A program that exits as it starts makes `proctor_start` fail with the last 20 lines of its log.

`proctor_stop NAME` stops one, and `proctor_stop_all` stops every one still recorded, then takes down every Compose project the kit started (`docker compose down --volumes --remove-orphans`). Stopping sends SIGTERM to the whole process group, so the program's children stop with it, waits up to `proctor_stop_grace` seconds (default 10), and sends SIGKILL to what is left. A process that has already exited is reported and skipped; one whose pid now belongs to another program, known by its start time, is left alone. `proctor_stop_all` returns 1, keeping the record, when something couldn't be stopped, so `down` fails and the run says so.

A group of its own is what lets `down` stop a server's children, but it takes the server out of the process group Proctor stops after `down` ([Parallel instances](parallel-instances.md#start-the-environment-from-proctor)), so stop what `proctor_start` started with `proctor_stop_all`. The kit makes the group with `setsid` (Linux), or else `perl` (macOS), or else the shell's job control, and fails when none of them gives the program its own group.

## Waiting until it answers

| Function | Waits until |
|---|---|
| `proctor_wait_tcp HOST:PORT [SECONDS [NAME]]` | something accepts a TCP connection on the address |
| `proctor_wait_http URL [SECONDS [NAME]]` | a `GET` of the URL answers with a 2xx or 3xx status, without following redirects or using a proxy; an `https` URL is checked against the system's roots, or the PEM file in `proctor_wait_cacert` |

Each tries every 0.2 s until `SECONDS` (default `proctor_wait_seconds`, else 60) have passed, then fails naming what it waited for and the last answer:

```text
proctor kit: gave up after 30s waiting for http://127.0.0.1:20000/readyz (app) to answer with a 2xx or 3xx status: the last answer was HTTP 503
```

With `NAME`, a process `proctor_start` started, the wait stops as soon as that process exits, and prints the last 20 lines of its log instead of waiting out the deadline. A URL with a user or password in it is refused, since the messages name it. `proctor_wait_http` needs `curl`, and `proctor_wait_tcp` and `proctor_port` need `bash`, `nc` or `python3`.

## Credentials and the binding

`proctor_env NAME VALUE` appends `NAME=VALUE` to `PROCTOR_ENV_FILE`, the file Proctor reads credentials from before its own environment ([Parallel instances](parallel-instances.md#start-the-environment-from-proctor)). The value is written as it is, with no quoting, since Proctor takes everything after the first `=`. It refuses a name that isn't letters, digits and `_`, a name already in the file, and a value with a line break, and keeps the file at mode 0600. It never prints the value, in its messages or anywhere else, so a secret given to it reaches only the file, and Proctor hides every value of the file in the scripts' logs and the report.

The binding is YAML, so a value from the environment must be quoted before it goes into it. `proctor_yaml VALUE` prints the value as a single-quoted YAML scalar, doubling each `'`, and refuses a line break or another control character than a tab, without showing the value. `proctor_write FILE` writes its standard input to `FILE`, an absolute path, through a new file of mode 0600 in the same folder that it then renames into place, so a reader never sees half a binding; it refuses a symbolic link or a folder at `FILE`. Keep secrets out of the binding: put them in `PROCTOR_ENV_FILE` and name them with `<key>_env`.

`proctor_random [BYTES]` prints `BYTES` (default 16, at most 256) random bytes from `/dev/urandom` in hexadecimal, for a password the environment makes up for itself.

## Ports and folders

`proctor_port OFFSET` prints instance `PROCTOR_INSTANCE`'s port number `OFFSET`: `proctor_port_base + (PROCTOR_INSTANCE - 1) × proctor_port_stride + OFFSET`, 20000 and 100 by default, so instance 1 has 20000 to 20099 and instance 2 has 20100 to 20199. `OFFSET` must be below the stride. It fails when something on `127.0.0.1` already listens on the port, naming it, so a port another program holds is found before the server that needs it fails in its own way. Set `proctor_port_base` before the first call when another project on the machine uses that range.

`proctor_instance_dir [PATH]` prints `PROCTOR_INSTANCE_DIR`, or makes (mode 0700) and prints the folder `PATH` below it, a relative path without `.` or `..` parts.

## Compose

`proctor_compose_up FILE...` starts a Compose project named `PROCTOR_INSTANCE_NAME`, the name a docker driver's `scope` uses ([Parallel instances](parallel-instances.md#give-each-instance-its-own-state)), from the files given, with `up --detach --wait`, which waits until every service with a health check is healthy, at most `proctor_wait_seconds` (default 120). Compose's output goes to `$PROCTOR_INSTANCE_DIR/logs/compose-<project>.log`, with the services' last 50 log lines when it fails. The project is recorded before it starts, so `proctor_stop_all` takes it down even when `up` failed halfway. `proctor_compose ARGS...` runs any other `docker compose` command on the project, such as `proctor_compose exec -T db psql`. A Compose file under `proctor/` belongs under `proctor/environments/` (INT-05).

## A local AWS emulator

`aws.compose.yaml` runs [Moto](https://github.com/getmoto/moto)'s server, `motoserver/moto:5.2.6` pinned by digest, for amd64 and arm64. Moto is maintained, Apache-2.0 licensed, needs no account or token to start, and serves DynamoDB, SQS, SES, KMS, S3, STS and most other services on one port. LocalStack, the common choice before, requires an account's auth token to start since its 2026.03.0 release, so a recipe built on it would fail for anyone without one.

`proctor_aws_up PORT [REGION]` starts the emulator as the Compose project `<instance name>-aws`, published on `127.0.0.1:PORT`, waits for its health check, then calls `proctor_aws_use` and `proctor_aws_check`. The kit makes reaching real AWS by mistake fail closed, three ways:

1. **No real credentials.** `proctor_aws_use ENDPOINT [REGION]` (default region `us-east-1`) unsets every `AWS_*` variable of the script, `AWS_PROFILE`, `AWS_SESSION_TOKEN` and `AWS_ROLE_ARN` among them, then exports fixed dummy keys, `AWS_ACCESS_KEY_ID=proctorkitlocal` and `AWS_SECRET_ACCESS_KEY=proctor-kit-local-not-a-secret`, points `AWS_CONFIG_FILE` and `AWS_SHARED_CREDENTIALS_FILE` at `/dev/null` so no profile is read, and sets `AWS_EC2_METADATA_DISABLED=true` so no instance role is fetched. Real AWS refuses those keys.
2. **The endpoint is forced and local.** It exports `AWS_ENDPOINT_URL`, which current AWS SDKs and the AWS CLI send every request to, and refuses an endpoint whose host isn't `127.x.x.x`, `[::1]`, `localhost`, a name under `.localhost` or `.internal`, or a single-label name such as a Compose service, naming one under `amazonaws.com`, `amazonaws.com.cn`, `api.aws`, `on.aws` or `.aws` as AWS. The address is checked as written; a name isn't resolved.
3. **The account is checked.** `proctor_aws_check [ACCOUNT]` asks the endpoint for STS `GetCallerIdentity` and fails unless it answers with the emulator's account, `000000000000` (`proctor_aws_account`), which the recipe gives Moto. An endpoint that answers for another account, or doesn't answer with one, stops the script before anything else is sent to it:

   ```text
   proctor kit: http://127.0.0.1:20997 answered for AWS account 123456789012, not the emulator's 000000000000; nothing more is sent to it
   ```

`proctor_aws_call SERVICE TARGET JSON` sends one request of a JSON protocol, such as `proctor_aws_call dynamodb DynamoDB_20120810.CreateTable '{...}'` or `proctor_aws_call sqs AmazonSQS.CreateQueue '{"QueueName":"jobs"}'`, to the checked endpoint and prints the answer, so `up` can make tables and queues without the AWS CLI. It refuses to run until `proctor_aws_check` has passed for the current endpoint, and its requests carry a placeholder signature that only an emulator accepts. With the AWS CLI installed, `aws` commands run after `proctor_aws_use` reach the emulator too.

What runs outside the script needs the same settings: give an application in Compose `AWS_ENDPOINT_URL: http://<emulator service>:5000` with the dummy keys, and the dynamodb and sqs drivers the endpoint in the binding and the keys through `PROCTOR_ENV_FILE`, as the example does. An SDK too old for `AWS_ENDPOINT_URL` ignores it and sends to AWS with the dummy keys, which AWS refuses; configure its endpoint in the application.

## Redis with Sentinel

`redis.compose.yaml` runs Redis 8.12.0 (`redis:8.12.0-alpine`, pinned by digest) and one Sentinel monitoring it, with no persistence and read-only root file systems. `proctor_redis_up PORT SENTINEL_PORT [MASTER]` starts it as the Compose project `<instance name>-redis`, Redis on `127.0.0.1:PORT` and Sentinel on `127.0.0.1:SENTINEL_PORT`, watching the master `MASTER` (default `mymaster`), and waits until Sentinel names the master. The two containers share one network namespace, so Sentinel gives the master's address as `127.0.0.1:PORT`, which a client on the host, such as Proctor's [redis driver](../reference/drivers.md#redis-checks) with `sentinel: { addresses: ["127.0.0.1:<SENTINEL_PORT>"], master: <MASTER> }` or an application `proctor_start` started, can reach. A client in another container can't use that address; give such an application `network_mode: "service:redis"` in a Compose file of its own project, or use Redis without Sentinel. The recipe has no password; it is published on `127.0.0.1` only.

## Addresses for guarded clients

An application that refuses to call private addresses refuses a sim on a default Compose network, and one that ignores `HTTPS_PROXY` must find the sim under the real host's name. [SSRF-guarded clients](../reference/drivers.md#ssrf-guarded-clients) and [Clients that ignore the proxy](../reference/drivers.md#clients-that-ignore-the-proxy) show the Compose recipes; two functions give them their addresses:

- `proctor_fake_subnet [INDEX]` prints instance `PROCTOR_INSTANCE`'s `/28` of `192.88.99.0/24`, the block those pages explain, such as `192.88.99.0/28` for instance 1 and `192.88.99.16/28` for instance 2, so each instance's network is its own and Docker doesn't refuse one for overlapping another. With `INDEX`, it prints one address of the slice instead: `0` the gateway Docker takes, the slice's first host address (`192.88.99.1`), and `1` to `13` an address for a container (`192.88.99.2` to `192.88.99.14`). The block holds 16 slices, so instance 17 has none and fails. `proctor_fake_offset` (default 0) moves every instance up that many slices, for a second project that runs on the machine at the same time, and `proctor_fake_prefix` (default `192.88.99`) takes the slices from another `/24`.
- `proctor_extra_hosts ADDRESS HOST...` prints a Compose `extra_hosts` list that points each host name at `ADDRESS`, an IPv4 address, as one YAML line: `proctor_extra_hosts 192.88.99.2 api.vendor.example.test accounts.vendor.example.test` prints `['api.vendor.example.test:192.88.99.2', 'accounts.vendor.example.test:192.88.99.2']`, for a Compose file the script writes with `proctor_write`. It refuses a name that isn't in lower case, one given twice, and an address that isn't IPv4.

## One-shot jobs

An application that runs once and exits, such as a nightly invoice run, an import or a report, is started by a cli `act` command, such as a script that runs it with `docker compose run`, and checked by its exit code, what it printed and what it changed ([CLI checks](../reference/drivers.md#cli-checks)). `proctor_compose_run_logged SERVICE [ARGS...]` runs `docker compose run --rm -T SERVICE ARGS...` in the instance's Compose project, and keeps the job's two streams apart:

- Standard output passes through untouched, so the step's `stdout_text` and `stdout_json` hold what the job printed, and standard input reaches the job, so the step's `stdin` does too.
- Each line on standard error is appended, as it arrives, to `proctor_app_log`, the absolute path of the binding's `app_logs.file` ([Application logs](specifications.md#application-logs)): a line that is a JSON object as it is, and any other line as `{"level":"INFO","msg":"<the line>","service":"<SERVICE>","stream":"stderr"}`, with `"` and `\` escaped, a tab as `\t` and other control characters as `\u00XX`. `proctor_log_level` sets that level (default `INFO`); empty lines are skipped. Compose's own progress output is off (`--progress quiet`), so only the job's lines arrive. The scenario's app-log check then reads them like any other line: an `ERROR` line fails the scenario unless `expect_logs` lists it.
- It returns the job's exit code, so a script with `set -e` exits with it, and the step's `exit_code` is the job's.

The project is `PROCTOR_INSTANCE_NAME`, as for `proctor_compose`, and Compose finds the project's files through `COMPOSE_FILE` or in the folder it runs in: give it the files `up` started the project with. A cli command gets only `PATH`, `HOME`, `TMPDIR` and what its policy gives, so the policy passes the instance's variables, and `up` writes the rest into the binding:

```yaml
# proctor/proctor.yaml
app_logs: {}
drivers:
  cli:
    official: cli
    policy:
      commands:
        invoices:
          program: proctor/environments/invoices.sh
          kind: act
          targets: [invoices]
          extra_args: 1
          timeout: 1m
          env: [PROCTOR_KIT_DIR, APP_LOG, COMPOSE_FILE]
          fixed_env: { PROCTOR_INSTANCE: "${instance.index}", PROCTOR_INSTANCE_NAME: "${instance.name}", PROCTOR_INSTANCE_DIR: "${instance.dir}" }
```

```sh
#!/bin/sh
# proctor/environments/invoices.sh
set -eu
. "$PROCTOR_KIT_DIR/proctor-env.sh"
proctor_app_log=$APP_LOG
proctor_compose_run_logged invoices "$@"
```

```sh
# in up, after proctor_compose_up
log=$(proctor_instance_dir logs)/app.log
: >"$log"
proctor_write "$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: $PROCTOR_INSTANCE_NAME
app_logs: { file: $(proctor_yaml "$log") }
drivers:
  cli:
    values:
      PROCTOR_KIT_DIR: $(proctor_yaml "$PROCTOR_KIT_DIR")
      APP_LOG: $(proctor_yaml "$log")
      COMPOSE_FILE: $(proctor_yaml "$PWD/proctor/environments/compose.yaml")
YAML
```

```yaml
- id: invoices
  do: cli.run
  with: { command: invoices, args: ["${run.id}"] }
  expect: { equal: { $.exit_code: 3, $.stdout_json.sent: 2, $.stdout_json.failed: 1 } }
```

Give the service a Compose profile of its own, such as `profiles: [jobs]`, so `proctor_compose_up` doesn't start it with the rest: `up --wait` fails on a container that exits, and `docker compose run` starts a service whatever its profile. The command's `timeout` bounds the whole job, Compose's start included, and can't be longer than `time_limits.max_call` (TIME-13). Like any act, the step needs a later state check (EXE-07), such as a read of what the job wrote.

## A read-only database role

The [postgres driver](../reference/drivers.md#postgresql-checks) reads with a role that can only read the tables `proctor.yaml` declares, and refuses one that can do more (DB-04). `proctor_pg_reader DSN ROLE TABLE...` makes that role:

```sh
reader_pw=$(proctor_pg_reader "postgres://postgres:$admin_pw@127.0.0.1:$db_port/app?sslmode=disable" "proctor_reader_$PROCTOR_INSTANCE" public.orders customers)
proctor_env APP_DB_READER_DSN "postgres://proctor_reader_$PROCTOR_INSTANCE:$reader_pw@127.0.0.1:$db_port/app?sslmode=disable"
```

- It connects to `DSN` with `psql`, as a role that can create roles and grant on the tables, such as the database's owner. It creates `ROLE`, or takes the one there is, and gives it `LOGIN`, a new random password and none of `SUPERUSER`, `CREATEDB`, `CREATEROLE`, `REPLICATION` and `BYPASSRLS`. It takes the role out of every role it is a member of and revokes what was granted to it on every table, sequence and schema of the database, so a role an earlier run left converges too, then grants `CONNECT` on the database, `USAGE` on each table's schema and `SELECT` on each table.
- Then it checks, as DB-04 will, what the role can do, through `PUBLIC` included: a membership, an object it owns, `CREATE` in a schema, another privilege on a table or view, reading one it wasn't given, and `USAGE` or `UPDATE` on a sequence. It fails listing each one, so a database that grants too much to `PUBLIC` shows in `up`, not as a run that won't start:

  ```text
  proctor kit: the role proctor_reader_1 can do more than read the tables it lists, so the postgres driver would refuse it (DB-04):
    can CREATE in schema public
    can read public.api_keys, which proctor_pg_reader wasn't given
  proctor kit: PostgreSQL 14 and older let every role CREATE in public; revoke it with REVOKE CREATE ON SCHEMA public FROM PUBLIC
  ```

- It prints only the password, 48 hexadecimal characters, which a DSN can hold as it is: put it in `PROCTOR_ENV_FILE` with `proctor_env`, never in the binding. psql's messages are shown without it.
- `ROLE` and each `TABLE` are lower-case, unquoted names, a `TABLE` as `table` or `schema.table`, as the policy's `objects` are; an object that isn't a table or view fails. A role belongs to the whole server, so instances that share one server need a role each, such as `proctor_reader_$PROCTOR_INSTANCE`; one name for all would have each instance change the others' password.
- The role logs in with a password, so `pg_hba.conf` must let it: the `postgres` image's default line, `host all all all scram-sha-256`, does. A server with a stricter file needs a line for it above any that rejects it, such as `hostssl app proctor_reader_1 0.0.0.0/0 scram-sha-256` (`host` without TLS), and `SELECT pg_reload_conf()`.
- It needs `psql` on `PATH`, or `proctor_psql` set to a command that runs one, such as `proctor_psql="docker compose --project-name $PROCTOR_INSTANCE_NAME exec -T db psql"`, which the kit splits at spaces; the DSN is then the one the database's container reaches. `psql` gets the DSN as an argument, so other users of the machine can see it in the process list while it runs.

## Watching a subprocess

`proctor-spy` shows how the application starts another program, such as a command-line tool it bundles or an agent it runs, without changing that program: the arguments it gets, the names of its environment variables, and whether a secret reached it. It is a small static program, in every release archive beside `proctor` and built by `scripts/build.sh`; the Linux archives' copy runs in a container from a Mac too ([Simulators in containers](../reference/drivers.md#simulators-in-containers) says how to get it and how to cross-build it). It isn't a driver: it runs inside the environment, in front of the real program, and a scenario reads what it wrote.

```sh
PROCTOR_SPY_OUT=/spy PROCTOR_SPY_SECRETS=/run/proctor-spy/secrets.env proctor-spy -- /usr/local/bin/vendor-cli sync --verbose
```

It writes one JSON file into the folder `PROCTOR_SPY_OUT` names, `<time in ns>-<pid>.json`, so the files sort by time, then replaces itself with the program (`execve`): the program has the same process, standard streams, environment and signals, and its exit code is the caller's. Started under another name, such as a copy named `vendor-cli`, it runs `$PROCTOR_SPY_REAL_DIR/vendor-cli` with its arguments the same way, with the name it was started by as the program's `argv[0]`.

| Field | Holds |
|---|---|
| `time`, `pid`, `program`, `dir` | when it ran, its process ID, which the program keeps, the program's absolute path and the working folder |
| `argv` | the program's arguments, `argv[0]` first, with each secret's value replaced by `[redacted]` |
| `env_names` | the names of its environment variables, sorted, without the spy's own `PROCTOR_SPY_*`; never a value |
| `secrets_checked` | how many secrets `PROCTOR_SPY_SECRETS` named, 0 without it, so a check can show the search ran |
| `secret_hits` | the names of the secrets whose value appears in an argument or in an environment variable's value, sorted |
| `secret_places` | for each of those, where: `argv 2` or `env VENDOR_API_KEY` |

- `PROCTOR_SPY_SECRETS` names a file of `NAME=VALUE` lines, the format of `PROCTOR_ENV_FILE`, with blank lines and lines starting with `#` skipped; mount it read-only. A value shorter than 8 bytes is refused, since it would be found where it isn't, and the file's values are never written or shown.
- Anything that keeps it from writing its record (`PROCTOR_SPY_OUT` unset, not an absolute path or not a folder it can write, a malformed secrets file) stops it before the program starts, with a `proctor-spy: ...` line on standard error and exit 127 (126 for a program it can't run), so a program never runs unrecorded. Give the container's user a folder it can write, and the host a way to read it, such as a bind mount.
- It refuses to run itself, such as `PROCTOR_SPY_REAL_DIR` pointing at the folder it was mounted into.

To put it in front of a program the application finds on `PATH`, give the application a folder first on its `PATH` holding a copy of `proctor-spy` named like the program, and `PROCTOR_SPY_REAL_DIR` the folder of the real one. For a program the application runs by its absolute path, such as one bundled in its image, copy the real program out of the image, and mount it beside the spy, which takes its place:

```sh
docker create --name myapp-spy-copy myapp:test >/dev/null
docker cp myapp-spy-copy:/usr/local/bin/vendor-cli "$PROCTOR_INSTANCE_DIR/real/vendor-cli"
docker rm myapp-spy-copy >/dev/null
```

```yaml
# proctor/environments/compose.spy.yaml, used by local runs only
services:
  app:
    environment:
      PROCTOR_SPY_OUT: /spy
      PROCTOR_SPY_SECRETS: /run/proctor-spy/secrets.env
      PROCTOR_SPY_REAL_DIR: /opt/proctor-spy/real
    volumes:
      - ./.proctor-sims/proctor-spy:/usr/local/bin/vendor-cli:ro
      - ${PROCTOR_INSTANCE_DIR:?}/real:/opt/proctor-spy/real:ro
      - ${PROCTOR_INSTANCE_DIR:?}/spy:/spy
      - ${PROCTOR_INSTANCE_DIR:?}/spy-secrets.env:/run/proctor-spy/secrets.env:ro
```

A scenario reads the records with the [fs driver](../reference/drivers.md#file-checks), a root on the folder: `fs.tree` lists them and counts them, and `fs.read` with `format: json` reads one, such as the path a `fs.tree` step saved from `$.entries[0].path`, with `$.json.secret_hits` expected to be `[]` and `$.json.secrets_checked` to be the number of secrets.

The spy changes what runs in the container, so use it only in local runs, never in the environment an [authoritative run](ci-github.md) checks. A bind mount leaves the image's digest alone: authoritative mode's check that the binding's `built_digest` equals its `running_digest` (REP-11) still passes, while the container runs a program the image doesn't hold. A spy built into an image of its own changes the running digest instead, and REP-11 refuses the run (exit 4).

## What the kit needs

A POSIX `sh` (dash, bash, BusyBox ash and macOS's `sh` work), `awk`, `sed`, `od`, `mktemp`, `tr` and `date +%s`; `setsid` or `perl` for `proctor_start`; `ps` where there is no `/proc`; `curl` for waiting on HTTP and for the AWS functions; `bash`, `nc` or `python3` for TCP; `psql` for `proctor_pg_reader`; and Docker with Compose v2 for the recipes and `proctor_compose_run_logged`, Compose 2.20 or later for its `--progress quiet`.

## Functions and variables

| Name | What it does |
|---|---|
| `proctor_start NAME PROGRAM [ARGS...]`, `proctor_stop NAME`, `proctor_stop_all` | [Processes](#processes) |
| `proctor_wait_tcp`, `proctor_wait_http` | [Waiting until it answers](#waiting-until-it-answers) |
| `proctor_env NAME VALUE`, `proctor_yaml VALUE`, `proctor_write FILE`, `proctor_random [BYTES]` | [Credentials and the binding](#credentials-and-the-binding) |
| `proctor_port OFFSET`, `proctor_instance_dir [PATH]` | [Ports and folders](#ports-and-folders) |
| `proctor_compose_up FILE...`, `proctor_compose ARGS...` | [Compose](#compose) |
| `proctor_fake_subnet [INDEX]`, `proctor_extra_hosts ADDRESS HOST...` | [Addresses for guarded clients](#addresses-for-guarded-clients) |
| `proctor_compose_run_logged SERVICE [ARGS...]` | [One-shot jobs](#one-shot-jobs) |
| `proctor_aws_up`, `proctor_aws_use`, `proctor_aws_check`, `proctor_aws_call` | [A local AWS emulator](#a-local-aws-emulator) |
| `proctor_redis_up` | [Redis with Sentinel](#redis-with-sentinel) |
| `proctor_pg_reader DSN ROLE TABLE...` | [A read-only database role](#a-read-only-database-role) |
| `proctor_say MESSAGE`, `proctor_fail MESSAGE` | print `proctor kit: MESSAGE` on stderr; `proctor_fail` then exits 1 |
| `proctor_kit_version` | prints the version of the build the kit came from |
| `proctor_port_base`, `proctor_port_stride` | 20000 and 100: where instance 1's ports start, and how many each instance has |
| `proctor_wait_seconds` | the default deadline of a wait (60) and of a Compose start (120) |
| `proctor_stop_grace` | seconds between SIGTERM and SIGKILL (10) |
| `proctor_wait_cacert` | the PEM file an `https` wait trusts |
| `proctor_aws_account` | the emulator's account, `000000000000` |
| `proctor_fake_prefix`, `proctor_fake_offset` | `192.88.99` and 0: the `/24` `proctor_fake_subnet` cuts, and the slice instance 1 takes |
| `proctor_app_log`, `proctor_log_level` | the binding's `app_logs.file`, and the level of a plain stderr line (`INFO`), for `proctor_compose_run_logged` |
| `proctor_psql` | the command `proctor_pg_reader` runs psql with (`psql`) |
