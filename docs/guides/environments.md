# Environments

The [environment scripts](parallel-instances.md#start-the-environment-from-proctor) `prepare`, `up` and `down` start and stop what a suite runs against. Most of what they do is the same in every project: start a server and stop it again, its children included; wait until it answers; write credentials to `PROCTOR_ENV_FILE` and the binding without leaking them; give each instance its own ports and folders; make a database user that can only read what the checks read; start a local AWS emulator, a Redis with Sentinel or a Kafka broker. The environment kit does these, so a script holds only what is particular to the project. [`examples/environment/`](../../examples/environment/README.md) is a whole environment built with it.

The kit is part of each build of Proctor: a POSIX `sh` library, `proctor-env.sh`, and three Compose recipes, `aws.compose.yaml`, `kafka.compose.yaml` and `redis.compose.yaml`, with their images pinned by digest.

## Get the kit

`proctor run` and `proctor mutate` write the kit of the running build into a folder of the checkout's own (`kit-<hash>` beside `shared/`, see [Parallel instances](parallel-instances.md#start-the-environment-from-proctor)) and give its path to `prepare`, `up` and `down` as `PROCTOR_KIT_DIR`. A script sources the library from there:

```sh
#!/bin/sh
set -eu
. "${PROCTOR_KIT_DIR:?run this from proctor run}/proctor-env.sh"
```

So the library and the recipes are always the ones of the `proctor` that runs the scripts: there is no copy in the repository to fall behind, and upgrading Proctor upgrades the kit. Pin the kit by pinning Proctor, the way [Requirements](install.md#requirements) pins any feature: list `environment.kit` in `requires.features`, and set `requires.proctor` to the release your scripts were written against. `proctor_kit_version` prints the version of the build the kit came from.

Proctor runs each script as a program, so it must start with `#!`, such as `#!/bin/sh`, and be executable: `chmod +x proctor/env/*.sh`, and commit the mode, which Git keeps (`git update-index --chmod=+x FILE` sets it where the file system can't). Validation refuses a script that isn't (ENV-01).

### Keep it up while you write

While you write the scripts or the specifications, start the environment with `proctor env up`, so a failing scenario leaves it up to look at, run against it with `proctor run --instance N` as often as needed, and stop it with `proctor env down`; the scripts run exactly as `proctor run` runs them, with nothing to set by hand ([Keep an environment up](parallel-instances.md#keep-an-environment-up)). A CI job starts the environment the same way, from the base commit's scripts, with [`--base-environment`](ci-github.md#the-environment-from-the-base-commit).

For a script that runs outside Proctor, `proctor kit DIR` writes the kit into `DIR`, making the folder (mode 0700) when it is missing and replacing the kit's files in it, never through a symbolic link, and prints the folder's absolute path for `PROCTOR_KIT_DIR`.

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
| `proctor_wait_log NAME PATTERN [SECONDS]` | a line that process `NAME` wrote to its log since `proctor_start` started it matches `PATTERN`, an extended regular expression as `grep -E` reads it, such as `'"msg":"consumer started"'` |
| `proctor_wait_cmd SECONDS [NAME] -- COMMAND [ARGS...]` | `COMMAND` exits 0: a program, or a function of the script, run with standard input from `/dev/null` |
| `proctor_wait_file PATH [SECONDS [NAME]]` | `PATH`, an absolute path, is a regular file that isn't empty |

Each tries every 0.2 s until `SECONDS` (default `proctor_wait_seconds`, else 60; `proctor_wait_cmd` has no default) have passed, then fails naming what it waited for and the last answer:

```text
proctor kit: gave up after 30s waiting for http://127.0.0.1:20000/readyz (app) to answer with a 2xx or 3xx status: the last answer was HTTP 503
```

With `NAME`, a process `proctor_start` started, the wait stops as soon as that process exits, and prints the last 20 lines of its log instead of waiting out the deadline. A URL with a user or password in it is refused, since the messages name it. `proctor_wait_http` needs `curl`, and `proctor_wait_tcp` and `proctor_port` need `bash`, `nc` or `python3`.

`proctor_wait_cmd` waits on what the other waits can't see, such as a client's own check or a file inside a container. `SECONDS` comes first, and is needed, because `--` ends the kit's arguments and `COMMAND` takes the rest. A try that runs past the deadline is stopped with SIGTERM. Each try's output is thrown away, except the last one's: when the wait gives up, it prints the try's exit status and the last 10 lines it wrote, so don't wait on a command that prints a secret. Its messages name only the program, never its arguments, so a password given to it as an argument isn't shown, though other users of the machine can see the arguments in the process list while it runs; give a secret through the environment instead, such as `REDISCLI_AUTH` to `redis-cli`:

```sh
ca_ready() {
  proctor_compose exec -T emulator test -s /certs/ca.pem
}
proctor_wait_cmd 60 -- ca_ready
proctor_wait_file "$PROCTOR_INSTANCE_DIR/app/ready" 30 app
```

`proctor_wait_file` fails at once on a symbolic link or a folder at `PATH`. It sees the file as soon as it holds a byte, so a program that writes the file in pieces should write it under another name and rename it into place, as `proctor_write` does.

`proctor_wait_log` is for a program with no port to wait on, such as a worker that consumes a queue: wait for the line it writes once it is ready, such as after its consumer has joined its group, not one it writes as it starts, since a message produced before it consumes can be missed or wait out a step's window. It reads `$PROCTOR_INSTANCE_DIR/logs/NAME.log` from where it stood when `proctor_start` started `NAME`, so a line from an earlier start doesn't count, stops as soon as the process exits, and prints the log's last 20 lines when it gives up. For a service in Compose, follow its log with [`proctor_compose_logs`](#services-in-compose) and wait on that.

## Credentials and the binding

`proctor_env NAME VALUE` appends `NAME=VALUE` to `PROCTOR_ENV_FILE`, the file Proctor reads credentials from before its own environment ([Parallel instances](parallel-instances.md#start-the-environment-from-proctor)). The value is written as it is, with no quoting, since Proctor takes everything after the first `=`. It refuses a name that isn't letters, digits and `_`, a name already in the file, and a value with a line break, and keeps the file at mode 0600. It never prints the value, in its messages or anywhere else, so a secret given to it reaches only the file, and Proctor hides every value of the file in the scripts' logs and the report. So give it only secrets: a path that isn't one, such as the instance's folder, goes into the binding as plain text ([Give each instance its own state](parallel-instances.md#give-each-instance-its-own-state)).

The binding is YAML, so a value from the environment must be quoted before it goes into it. `proctor_yaml VALUE` prints the value as a single-quoted YAML scalar, doubling each `'`, and refuses a line break or another control character than a tab, without showing the value. `proctor_write FILE` writes its standard input to `FILE`, an absolute path, through a new file of mode 0600 in the same folder that it then renames into place, so a reader never sees half a binding; it refuses a symbolic link or a folder at `FILE`. Keep secrets out of the binding: put them in `PROCTOR_ENV_FILE` and name them with `<key>_env`.

`proctor_random [BYTES]` prints `BYTES` (default 16, at most 256) random bytes from `/dev/urandom` in hexadecimal, for a password the environment makes up for itself.

## Tools the scripts need

`proctor_need TOOL...` checks that every program named is on `PATH`, and fails with one line that names all the missing ones, so a machine short of three tools learns it in one run instead of three:

```sh
proctor_need curl jq docker compose proctor-sim-http
```

```text
proctor kit: up.sh needs jq and proctor-sim-http, which aren't on PATH
```

- `compose` stands for Docker's Compose plugin, `docker compose`, at least 2.20, the version the kit's functions need ([What the kit needs](#what-the-kit-needs)); a machine with an older one fails with its version named.
- On macOS, a script that Proctor runs from an editor or an agent can get a shorter `PATH` than a terminal, without Docker Desktop's programs. When `docker` isn't on `PATH`, the kit looks for it in `/Applications/Docker.app/Contents/Resources/bin`, then `/opt/homebrew/bin`, and adds the first folder that holds it to the end of `PATH`, saying so. Every kit function that runs `docker` does the same, so a script needs no `PATH` fix-up of its own.

## Ports and folders

`proctor_port OFFSET` prints instance `PROCTOR_INSTANCE`'s port number `OFFSET`: `proctor_port_base + (PROCTOR_INSTANCE - 1) × proctor_port_stride + OFFSET`, 20000 and 100 by default, so instance 1 has 20000 to 20099 and instance 2 has 20100 to 20199. `OFFSET` must be below the stride. When something on `127.0.0.1` already listens on the port, it says so and waits for the port to be released, checking every half second for up to `proctor_port_wait` seconds (default 30; 0 fails at once), since a container the last environment's `down` stopped, such as the previous mutant's, can hold its port for a moment after; then it fails naming the port, so a port another program holds is found before the server that needs it fails in its own way (feature `environment.kit_port_wait`). Set `proctor_port_base` before the first call when another project on the machine uses that range.

`proctor_instance_dir [PATH]` prints `PROCTOR_INSTANCE_DIR`, or makes (mode 0700) and prints the folder `PATH` below it, a relative path without `.` or `..` parts.

## Compose

`proctor_compose_up FILE...` starts a Compose project named `PROCTOR_INSTANCE_NAME`, the name a docker driver's `scope` uses ([Parallel instances](parallel-instances.md#give-each-instance-its-own-state)), from the files given, with `up --detach --wait`, which waits until every service with a health check is healthy, at most `proctor_wait_seconds` (default 120). Compose's output goes to `$PROCTOR_INSTANCE_DIR/logs/compose-<project>.log`, with the services' last 50 log lines when it fails. The project is recorded before it starts, so `proctor_stop_all` takes it down even when `up` failed halfway. `proctor_compose ARGS...` runs any other `docker compose` command on the project, such as `proctor_compose exec -T db psql`. A Compose file under `proctor/` belongs under `proctor/environments/` (INT-05).

## Services in Compose

An application that keeps running, such as an API or a worker, can run as a service of the instance's Compose project beside its databases; one that runs once and exits is a [one-shot job](#one-shot-jobs) instead. `proctor_compose_up` waits for each service's health check, so give every long-running service one that passes only once it is ready to serve: the [MongoDB](#mongodb) and [Cassandra](#cassandra) checks below show why a check can pass too early.

`proctor_compose_logs SERVICE [NAME]` follows the log of a running service of the instance's project into `$PROCTOR_INSTANCE_DIR/logs/NAME.log`, `NAME` being `SERVICE` unless given, as a process `proctor_start` starts, so `proctor_stop_all` stops it. The file gets the service's two streams, each line as the service wrote it, without Compose's prefix or colors, from the service's first line on, so nothing written while it started is lost; it stops growing when the service stops. Give it to the binding as `app_logs.file`, read in the application's own format ([Application logs](specifications.md#application-logs)), and wait for the service's ready line with `proctor_wait_log`:

```sh
proctor_compose_up "$PWD/proctor/environments/compose.yaml"
proctor_compose_logs worker
proctor_wait_log worker '"msg":"consumer started"' 60
log=$(proctor_yaml "$PROCTOR_INSTANCE_DIR/logs/worker.log")
proctor_write "$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: $PROCTOR_INSTANCE_NAME
app_logs: { file: $log }
YAML
```

It fails when the service isn't running, and needs a `NAME` when the service's name isn't one `proctor_start` takes (lower-case letters, digits, `_` and `-`).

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

`redis.compose.yaml` runs Redis 8.12.0 (`redis:8.12.0-alpine`, pinned by digest) and one Sentinel monitoring it, with no persistence and read-only root file systems. `proctor_redis_up PORT SENTINEL_PORT [MASTER [PASSWORD_ENV]]` starts it as the Compose project `<instance name>-redis-<PORT>`, so each instance has its own, and an instance can start two on other ports, such as a cache and a queue; Redis on `127.0.0.1:PORT` and Sentinel on `127.0.0.1:SENTINEL_PORT`, watching the master `MASTER` (default `mymaster`), and waits until Sentinel names the master. The two containers share one network namespace, so Sentinel gives the master's address as `127.0.0.1:PORT`, which a client on the host, such as Proctor's [redis driver](../reference/drivers/databases.md#redis-checks) with `sentinel: { addresses: ["127.0.0.1:<SENTINEL_PORT>"], master: <MASTER> }` or an application `proctor_start` started, can reach. A client in another container can't use that address; give such an application `network_mode: "service:redis"` in a Compose file of its own project, or use Redis without Sentinel. It is published on `127.0.0.1` only.

Without `PASSWORD_ENV`, Redis has no password. With it, the name of a variable, Redis requires a password (`requirepass`) and Sentinel logs in to it with the same one (`auth-pass`); Sentinel itself needs none, as the redis driver expects:

```sh
redis_port=$(proctor_port 3)
sentinel_port=$(proctor_port 4)
proctor_redis_up "$redis_port" "$sentinel_port" mymaster MYAPP_REDIS_PASSWORD
```

```yaml
drivers:
  cache:
    sentinel: { addresses: ["127.0.0.1:<SENTINEL_PORT>"], master: mymaster }
    password_env: MYAPP_REDIS_PASSWORD
```

- When the variable is empty or unset, the kit makes a password with `proctor_random 24` and writes it to `PROCTOR_ENV_FILE` with `proctor_env`, so the driver reads it there and Proctor hides it in the scripts' logs and the report. When the script has set it, the kit uses its value, which must be letters, digits, `.`, `_`, `~`, `+`, `/`, `=` and `-`, and writes nothing: put it in `PROCTOR_ENV_FILE` yourself unless Proctor's own environment has it.
- Either way the variable is exported afterwards, so an application `proctor_start` starts gets it. A name starting with `PROCTOR_` is refused.
- The password never appears in the kit's messages or the containers' arguments: Compose passes it to the two containers in their environment, which `docker inspect` shows to whoever may use Docker, and each writes it to its configuration file on its own tmpfs.

## Kafka

`kafka.compose.yaml` runs one Apache Kafka 4.4.0 broker (`apache/kafka:4.4.0`, pinned by digest) in KRaft mode, as its own controller, with its data on a tmpfs, a 384 MiB heap and a 1 GiB memory limit. `proctor_kafka_up PORT [TOPIC[:PARTITIONS]...]` starts it as the Compose project `<instance name>-kafka`, published and advertised on `127.0.0.1:PORT`, waits for its health check, then creates each `TOPIC` with `PARTITIONS` partitions (default 1) and one replica, leaving a topic that exists as it is:

```sh
kafka_port=$(proctor_port 2)
proctor_kafka_up "$kafka_port" orders.commands orders.created:3
```

- The broker never creates a topic on its own (`auto.create.topics.enable=false`), as many production clusters are set, so a topic the application uses that `up` didn't create fails where it is used instead of appearing with the broker's defaults. The kafka driver's ready check waits for every topic of its policy ([Kafka checks](../reference/drivers/brokers.md#kafka-checks)).
- A consumer group's first member joins without the broker's usual 3-second wait (`group.initial.rebalance.delay.ms=0`), so a worker starts consuming sooner; still wait for the worker's own ready line ([Workers](#workers)).
- The broker has no authentication or TLS, and is published on `127.0.0.1` only. A client on the host, such as the kafka driver with `bootstrap_servers: ["127.0.0.1:<PORT>"]` or an application `proctor_start` started, reaches it. A client in a container doesn't, since the broker tells every client to connect to `127.0.0.1:PORT`: run the Kafka of an application in Compose in the application's own Compose file.

## Addresses for guarded clients

An application that refuses to call private addresses refuses a sim on a default Compose network, and one that ignores `HTTPS_PROXY` must find the sim under the real host's name. [SSRF-guarded clients](../reference/drivers/fakes.md#ssrf-guarded-clients) and [Clients that ignore the proxy](../reference/drivers/fakes.md#clients-that-ignore-the-proxy) show the Compose recipes; two functions give them their addresses:

- `proctor_fake_subnet [INDEX]` prints instance `PROCTOR_INSTANCE`'s `/28` of `192.88.99.0/24`, the block those pages explain, such as `192.88.99.0/28` for instance 1 and `192.88.99.16/28` for instance 2, so each instance's network is its own and Docker doesn't refuse one for overlapping another. With `INDEX`, it prints one address of the slice instead: `0` the gateway Docker takes, the slice's first host address (`192.88.99.1`), and `1` to `13` an address for a container (`192.88.99.2` to `192.88.99.14`). The block holds 16 slices, so instance 17 has none and fails. `proctor_fake_offset` (default 0) moves every instance up that many slices, for a second project that runs on the machine at the same time, and `proctor_fake_prefix` (default `192.88.99`) takes the slices from another `/24`.
- `proctor_extra_hosts ADDRESS HOST...` prints a Compose `extra_hosts` list that points each host name at `ADDRESS`, an IPv4 address, as one YAML line: `proctor_extra_hosts 192.88.99.2 api.vendor.example.test accounts.vendor.example.test` prints `['api.vendor.example.test:192.88.99.2', 'accounts.vendor.example.test:192.88.99.2']`, for a Compose file the script writes with `proctor_write`. It refuses a name that isn't in lower case, one given twice, and an address that isn't IPv4.

## One-shot jobs

An application that runs once and exits, such as a nightly invoice run, an import or a report, is a service of the instance's Compose project that the [compose driver](../reference/drivers/programs.md#compose-jobs) runs once per step, checked by its exit code, what it printed and what it changed. Give the service a Compose profile of its own, such as `profiles: [jobs]`, so `proctor_compose_up` doesn't start it with the rest: `up --wait` fails on a container that exits, and the driver runs a service whatever its profile. `up` writes into the binding the project, the files it started it with, the variables they interpolate, and the job's image ID, and the binding's `app_logs.file` receives the job's stderr:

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
# in up
envdir=$(cd "$(dirname "$0")/../environments" && pwd)
export APP_IMAGE APP_PORT
proctor_compose_up "$envdir/compose.yaml"
log=$(proctor_instance_dir logs)/app.log
: >"$log"
built=$(docker image inspect --format '{{.Id}}' "$APP_IMAGE")
proctor_write "$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: $PROCTOR_INSTANCE_NAME
app_logs: { file: $(proctor_yaml "$log") }
images:
  invoices: { built_digest: "$built" }
drivers:
  jobs:
    project: $PROCTOR_INSTANCE_NAME
    files: [$(proctor_yaml "$envdir/compose.yaml")]
    values: { APP_IMAGE: $(proctor_yaml "$APP_IMAGE"), APP_PORT: "$APP_PORT" }
YAML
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
# in up, after proctor_compose_up
proctor_compose --file "$envdir/compose.yaml" run --rm --no-deps setup >/dev/null
```

What a job writes stays in its container; the driver copies the files and folders its `outputs` list into the binding's `outputs_dir` once it exits, for the fs driver to read ([Job outputs](../reference/drivers/programs.md#job-outputs)). A job that must overlap other steps, such as a second run that a lock should keep out while the first holds it, is [started](../reference/drivers/programs.md#started-jobs) with `start: true` instead of run.

## Workers

A worker consumes messages and has no port: start it on the host with `proctor_start`, or as a service with [`proctor_compose_logs`](#services-in-compose) following its log, and give the binding its log as `app_logs.file`.

- **Ready.** The broker drivers' ready checks wait for the broker and its topics or queues, not for the application's consumer, except the kafka driver's for each group of its policy's `ready_groups` ([Consumer groups](../reference/drivers/brokers.md#consumer-groups)). Otherwise wait in `up` for the line the worker writes once it consumes, such as after its consumer group has joined, with [`proctor_wait_log`](#waiting-until-it-answers). A line it writes as it starts, before it subscribes, doesn't do: the first scenario's message then waits for the group to join, and can outlast the step's window.
- **A message it must ignore.** A check that something didn't happen, such as `never`, a short `consistently` or a count of 0 rows, passes before the worker has even read a message it should drop, and the line the worker logs when it drops it can land in the next scenario's log window. Make the scenario wait until the worker has handled that message: send a valid marker message after it, on the same partition (the same key) or queue, and wait for the marker's effect, such as its row, before the absence check. A worker that reads in order has handled the earlier message by then. Where a broker driver can read how far the application's consumer has got, waiting for that does the same without a marker: `kafka.group_offsets` until `lag: 0` ([Consumer groups](../reference/drivers/brokers.md#consumer-groups)), or `rabbitmq.queue` until `messages: 0` ([Queue depth](../reference/drivers/brokers.md#queue-depth)).
- **A worker on RabbitMQ's default exchange**, consuming a queue the application publishes to by its name, is started by a publish to that queue, and what it consumes is seen through the firehose ([The default exchange and the firehose](../reference/drivers/brokers.md#the-default-exchange-and-the-firehose)); `up` turns the firehose on.

## SQLite files

An SQLite database is a file, so `up` has nothing to start for it: give each instance its own file under `$PROCTOR_INSTANCE_DIR` (the sqlite driver refuses a file inside the repository), let the application create it, and write its path into the binding. [SQLite checks](../reference/drivers/databases.md#sqlite-checks) says how the application and the driver share the file.

## Memory for JVM servers

Kafka and Cassandra run on the JVM, which sizes its heap from the memory it sees: on Docker Desktop, the whole VM's. Give each a heap and a memory limit, so two instances fit beside each other and a server isn't killed for memory halfway through a run:

| Server | Heap | `mem_limit` | Notes |
|---|---|---|---|
| Kafka (the kit's recipe) | `KAFKA_HEAP_OPTS: -Xmx384m -Xms384m` | `1g` | Uses about 400 MB, and starts in 10 to 20 s |
| Cassandra 5 | `MAX_HEAP_SIZE: 512M`, `HEAP_NEWSIZE: 128M` | `1400m` | Uses about 1.2 GB, so `1200m` is too tight; starts in 30 s to 2 min, so raise `proctor_wait_seconds` above its 120 s default when it is slower |

Docker Desktop's memory setting must hold every instance's servers at once: Cassandra, Kafka and a MySQL with a small buffer pool take about 2 GB per instance, before the application's own.

## A read-only database role

Each database driver reads as a user or role that can only read what `proctor.yaml` declares, never as the application, and refuses one that can do more before the first scenario (DB-04, MONGO-05). The kit makes that user for PostgreSQL, MySQL and MariaDB, MongoDB and Cassandra. Each function makes it again on every call, with a new random password, so a user an earlier run left converges; checks it as the driver will, so a server that grants too much shows in `up`, not as a run that won't start; and prints only the password, 48 hexadecimal characters, which a DSN or URI can hold as it is. Put the password in `PROCTOR_ENV_FILE` with `proctor_env`, never in the binding; the functions show the database's messages without it.

- A user belongs to the whole server, so instances that share one server need one each, such as `proctor_reader_$PROCTOR_INSTANCE`; one name for all would have each instance change the others' password.
- A grant names a table, so make the user after the application has made its tables, such as after its migrations ran or it answered: a table that doesn't exist yet fails.
- Each function runs the database's own client, `psql`, `mysql` or `mariadb`, `mongosh` or `cqlsh`, on `PATH`, or the command in a variable, which the kit splits at spaces, such as one that runs the client in the database's container with `proctor_compose exec -T`.
- `validate --binding` doesn't log in, so only the function and `run` show that the user proves.

### PostgreSQL

The [postgres driver](../reference/drivers/databases.md#postgresql-checks) reads with a role that can only read the tables `proctor.yaml` declares, and refuses one that can do more (DB-04). `proctor_pg_reader DSN ROLE TABLE...` makes that role:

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

- `ROLE` and each `TABLE` are lower-case, unquoted names, a `TABLE` as `table` or `schema.table`, as the policy's `objects` are; an object that isn't a table or view fails.
- The role logs in with a password, so `pg_hba.conf` must let it: the `postgres` image's default line, `host all all all scram-sha-256`, does. A server with a stricter file needs a line for it above any that rejects it, such as `hostssl app proctor_reader_1 0.0.0.0/0 scram-sha-256` (`host` without TLS), and `SELECT pg_reload_conf()`.
- It needs `psql` on `PATH`, or `proctor_psql` set to a command that runs one, such as `proctor_psql="docker compose --project-name $PROCTOR_INSTANCE_NAME exec -T db psql"`, which the kit splits at spaces; the DSN is then the one the database's container reaches. `psql` gets the DSN as an argument, so other users of the machine can see it in the process list while it runs.

### MySQL and MariaDB

The [mysql driver](../reference/drivers/databases.md#mysql-checks) reads with a user that holds `SELECT` on the declared tables and nothing else (DB-04). `proctor_mysql_reader ADMIN USER TABLE...` makes that user, on MySQL or MariaDB:

```sh
proctor_mysql="proctor_compose exec -T -e MYSQL_PWD db mysql"
reader_pw=$(proctor_mysql_reader "root:$root_pw" "proctor_reader_$PROCTOR_INSTANCE" app.users app.orders)
proctor_env APP_DB_READER_DSN "proctor_reader_$PROCTOR_INSTANCE:$reader_pw@tcp(127.0.0.1:$db_port)/app"
```

- `ADMIN` is `USER:PASSWORD` of an account that can create users and grant on the tables, such as `root`. The function runs the client as that user with the password in `MYSQL_PWD`, never in an argument, and the SQL on standard input. `proctor_mysql` (default `mysql`) is the command that runs the client: one in a container needs the variable passed in, with `-e MYSQL_PWD` as above, and the `mariadb` image's client is `mariadb`. An empty password, as in `root:`, leaves `MYSQL_PWD` alone, for an account that logs in through the server's socket.
- It drops `'USER'@'%'` when it exists and creates it, so whatever an earlier run granted it is gone, with the new password and `SELECT` on each `TABLE`, written `table`, in the client's database, or `database.table`, as the policy's `objects` are. The host is `'%'` because the driver connects from outside the database's container, through the Docker network's gateway, never as `localhost`.
- Then it checks what DB-04 will: each table exists and is a table or view; `SHOW GRANTS` gives the user nothing more; no anonymous account exists that a login could be taken for; on MySQL, `mandatory_roles` is empty; and on MariaDB 10.11 and later, `PUBLIC`, whose grants every account holds, holds nothing (`SHOW GRANTS FOR PUBLIC`):

  ```text
  proctor kit: the user proctor_reader_1 can do more than read the tables it lists, so the mysql driver would refuse it (DB-04):
    PUBLIC, and so every account, holds INSERT ON `app`.`users`
  ```

- `USER` is lower-case letters, digits and `_`, at most 32 characters, and each name in a `TABLE` letters, digits, `_` and `$`.

### MongoDB

The [mongodb driver](../reference/drivers/databases.md#mongodb-checks) reads with a user that can only `find` in the declared collections (MONGO-05). `proctor_mongo_reader ADMIN USER DATABASE COLLECTION...` makes that user:

```sh
proctor_mongosh="proctor_compose exec -T mongo mongosh"
reader_pw=$(proctor_mongo_reader "root:$root_pw" "proctor_reader_$PROCTOR_INSTANCE" shop orders users)
proctor_env APP_MONGO_READER_URI "mongodb://proctor_reader_$PROCTOR_INSTANCE:$reader_pw@127.0.0.1:$mongo_port/shop?authSource=shop"
```

- `ADMIN` is `USER:PASSWORD` of a user of the `admin` database that can manage users and roles, such as the root user the `mongo` image makes from `MONGO_INITDB_ROOT_USERNAME` and `MONGO_INITDB_ROOT_PASSWORD`. `proctor_mongosh` (default `mongosh`) is the command that runs mongosh, connected to the server without credentials: the function gives it both passwords on standard input, never in an argument, and its script logs in with them, so a mongosh in a container needs nothing passed in.
- It makes, or resets, a role named `USER` in `DATABASE` with only `find` on each `COLLECTION`, and the user `USER` in `DATABASE` with that role alone, so the URI's `authSource` is `DATABASE`. Then it checks what MONGO-05 will: every privilege the user holds, through every role, is `find`, `collStats` or `listIndexes` on a listed collection or `listCollections` or `dbStats` on the database, and the server enforces access control.

The `mongo` image's first start runs a temporary server, listening on `127.0.0.1` inside the container, to make the root user, then restarts it with access control. A health check that pings `127.0.0.1` passes against the temporary server, before the root user exists, so `proctor_compose_up` returns while logging in still fails. Ping the container's own address, where only the final server listens:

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

The node makes its built-in superuser, `cassandra` with the password `cassandra`, some seconds after it accepts connections, so a check that logs in as it passes only once logging in works; cqlsh reads the password from standard input, where it asks for it. Keep such a node on `127.0.0.1`. The application must now log in too, as a role of its own, such as through gocql's `PasswordAuthenticator`; an application written for a cluster without authentication needs that added.

```sh
proctor_cqlsh="proctor_compose exec -T cassandra cqlsh"
reader_pw=$(proctor_cassandra_reader cassandra:cassandra "proctor_reader_$PROCTOR_INSTANCE" shop.users shop.orders_by_user)
proctor_env APP_CASSANDRA_PASSWORD "$reader_pw"
```

- `ADMIN` is `USER:PASSWORD` of a role that can create roles and grant on the tables, such as the superuser. `proctor_cqlsh` (default `cqlsh`) is the command that runs cqlsh; the function adds `-u USER` and gives the password on standard input, never in an argument.
- It drops `ROLE` when it exists and creates it, with `LOGIN`, not a superuser, with the new password and `SELECT` on each `KEYSPACE.TABLE`, lower-case and unquoted. Making the role afresh, rather than changing its password, also keeps clear of Cassandra 5, which can refuse a second password change for a role within 5 seconds.
- Cassandra caches roles and credentials, for 2 s by default, so the function then logs in as the role, trying again for up to `proctor_cassandra_wait` seconds (15), and checks what DB-04 will from `LIST ALL PERMISSIONS` and `LIST ROLES`: no superuser, and no permission but `DESCRIBE` and `SELECT` on a listed table. The binding names the role in `username` and its password in `password_env` ([The cassandra binding and role](../reference/drivers/databases.md#the-cassandra-binding-and-role)).

## Watching a subprocess

`proctor-spy` shows how the application starts another program, such as a command-line tool it bundles or an agent it runs, without changing that program: the arguments it gets, the names of its environment variables, and whether a secret reached it. It is a small static program, in every release archive beside `proctor` and built by `scripts/build.sh`; the Linux archives' copy runs in a container from a Mac too, and `proctor kit --sims linux/<arch> DIR` writes it ([Simulators in containers](../reference/drivers/fakes.md#simulators-in-containers) says how, and how to cross-build it). It isn't a driver: it runs inside the environment, in front of the real program, and a scenario reads what it wrote.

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
| `secret_places` | where each was found, a list of `{ name, place }` sorted by `name`, such as `{ name: VENDOR_API_KEY, place: env VENDOR_API_KEY }` or `{ name: DB_PASSWORD, place: argv 2 }` |

- `PROCTOR_SPY_SECRETS` names a file of `NAME=VALUE` lines, the format of `PROCTOR_ENV_FILE`, with blank lines and lines starting with `#` skipped; mount it read-only. A value shorter than 8 bytes is refused, since it would be found where it isn't, and the file's values are never written or shown.
- When the folder `PROCTOR_SPY_OUT` names doesn't exist, it makes it, with mode 0700, but not its parent folders, so a mistyped path fails instead of making a tree somewhere else.
- Anything that keeps it from writing its record (`PROCTOR_SPY_OUT` unset, not an absolute path, a missing folder whose parent is missing too, or not a folder it can write, a malformed secrets file) stops it before the program starts, with a `proctor-spy: ...` line on standard error and exit 127 (126 for a program it can't run), so a program never runs unrecorded. Give the container's user a folder it can write, and the host a way to read it, such as a bind mount.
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

A scenario reads the records with the [fs driver](../reference/drivers/programs.md#file-checks), a root on the folder: `fs.tree` lists them and counts them, only those written since a mark with its [`after`](../reference/drivers/programs.md#file-checks), and `fs.read` with `format: json` reads one, such as the path a `fs.tree` step saved from `$.entries[0].path`, with `$.json.secret_hits` expected to be `[]` and `$.json.secrets_checked` to be the number of secrets. `secret_hits` and `secret_places` hold names and places, never a value, so a failure shows them, such as `got ["DB_PASSWORD"]`, instead of `[redacted]`: their field names end in `hits` and `places`, which [aren't sensitive names](../security-model.md#what-proctor-enforces), and each entry's `name` and `place` are fields of their own, so a secret named like `VENDOR_API_KEY` doesn't hide the place it reached. A secret's value is never in the record, and Proctor still hides every value it knows, wherever it appears.

The spy changes what runs in the container, so in front of a program the application's long-running services run, use it only in local runs, never in the environment an [authoritative run](ci-github.md) checks. A bind mount leaves the image's digest alone: authoritative mode's check that the binding's `built_digest` equals its `running_digest` (REP-11) still passes, while the container runs a program the image doesn't hold. A spy built into an image of its own changes the running digest instead, and REP-11 refuses the run (exit 4).

A [one-shot job](#one-shot-jobs) the compose driver runs can't bind the spy's folder, which is writable (COMPOSE-03), so the spy writes into the job's own container and the driver copies its records out with the job's [`outputs`](../reference/drivers/programs.md#job-outputs). Mount `proctor-spy` and the secrets file as read-only files, which a job may have; point `PROCTOR_SPY_REAL_DIR` at the folder the real program has in the image, when the spy takes a name found earlier on `PATH`, or mount a copy of the real program as a read-only file; and point `PROCTOR_SPY_OUT` at a folder of the container's own files in a folder the job's user can write, such as `/tmp/spy`, which the spy makes, not on a tmpfs, which is gone when the job exits. Each run is a new container, so the folder holds only that run's records:

```yaml
# proctor/environments/compose.yaml: the job's service
  invoices:
    image: ${APP_IMAGE:?}
    profiles: [jobs]
    environment:
      PROCTOR_SPY_OUT: /tmp/spy
      PROCTOR_SPY_REAL_DIR: /usr/bin
      PROCTOR_SPY_SECRETS: /run/proctor-spy/secrets.env
    volumes:
      - ./.proctor-sims/proctor-spy:/usr/local/bin/vendor-cli:ro
      - ${PROCTOR_INSTANCE_DIR:?}/spy-secrets.env:/run/proctor-spy/secrets.env:ro
```

```yaml
# proctor/proctor.yaml: the job's policy
        invoices: { service: invoices, kind: act, targets: [invoices], outputs: [/tmp/spy] }
```

A step saves the run's `$.outputs_folder`, and the fs steps read the records under `<folder>/tmp/spy`, with a root on the binding's `outputs_dir`. This works in an authoritative run too: the base commit's Compose files mount the spy, the report's `proof job_container` names every file mounted into the job, and the driver, not the tested commit, copies the records out. The records are written inside the container the tested image runs in, though, so the job's own code could write or change one there: a record shows what the spy saw only as far as the tested program leaves the folder alone.

## What the kit needs

A POSIX `sh` (dash, bash, BusyBox ash and macOS's `sh` work), `awk`, `sed`, `od`, `mktemp`, `tr`, `wc`, `grep` and `date +%s`; `setsid` or `perl` for `proctor_start`; `ps` where there is no `/proc`; `curl` for waiting on HTTP and for the AWS functions; `bash`, `nc` or `python3` for TCP; the database's client for each reader function, `psql`, `mysql` or `mariadb`, `mongosh` or `cqlsh`, on the host or in a container; and Docker with Compose v2 for the recipes and `proctor_compose_logs`.

## Functions and variables

| Name | What it does |
|---|---|
| `proctor_start NAME PROGRAM [ARGS...]`, `proctor_stop NAME`, `proctor_stop_all` | [Processes](#processes) |
| `proctor_wait_tcp`, `proctor_wait_http`, `proctor_wait_log`, `proctor_wait_cmd`, `proctor_wait_file` | [Waiting until it answers](#waiting-until-it-answers) |
| `proctor_env NAME VALUE`, `proctor_yaml VALUE`, `proctor_write FILE`, `proctor_random [BYTES]` | [Credentials and the binding](#credentials-and-the-binding) |
| `proctor_need TOOL...` | [Tools the scripts need](#tools-the-scripts-need) |
| `proctor_port OFFSET`, `proctor_instance_dir [PATH]` | [Ports and folders](#ports-and-folders) |
| `proctor_compose_up FILE...`, `proctor_compose ARGS...` | [Compose](#compose) |
| `proctor_compose_logs SERVICE [NAME]` | [Services in Compose](#services-in-compose) |
| `proctor_fake_subnet [INDEX]`, `proctor_extra_hosts ADDRESS HOST...` | [Addresses for guarded clients](#addresses-for-guarded-clients) |
| `proctor_aws_up`, `proctor_aws_use`, `proctor_aws_check`, `proctor_aws_call` | [A local AWS emulator](#a-local-aws-emulator) |
| `proctor_redis_up PORT SENTINEL_PORT [MASTER [PASSWORD_ENV]]` | [Redis with Sentinel](#redis-with-sentinel) |
| `proctor_kafka_up PORT [TOPIC[:PARTITIONS]...]` | [Kafka](#kafka) |
| `proctor_pg_reader DSN ROLE TABLE...` | [PostgreSQL](#postgresql) |
| `proctor_mysql_reader ADMIN USER TABLE...` | [MySQL and MariaDB](#mysql-and-mariadb) |
| `proctor_mongo_reader ADMIN USER DATABASE COLLECTION...` | [MongoDB](#mongodb) |
| `proctor_cassandra_reader ADMIN ROLE KEYSPACE.TABLE...` | [Cassandra](#cassandra) |
| `proctor_say MESSAGE`, `proctor_fail MESSAGE` | print `proctor kit: MESSAGE` on stderr; `proctor_fail` then exits 1 |
| `proctor_kit_version` | prints the version of the build the kit came from |
| `proctor_port_base`, `proctor_port_stride` | 20000 and 100: where instance 1's ports start, and how many each instance has |
| `proctor_port_wait` | 30: how many seconds `proctor_port` waits for a taken port to be released |
| `proctor_wait_seconds` | the default deadline of a wait (60) and of a Compose start (120) |
| `proctor_stop_grace` | seconds between SIGTERM and SIGKILL (10) |
| `proctor_wait_cacert` | the PEM file an `https` wait trusts |
| `proctor_aws_account` | the emulator's account, `000000000000` |
| `proctor_fake_prefix`, `proctor_fake_offset` | `192.88.99` and 0: the `/24` `proctor_fake_subnet` cuts, and the slice instance 1 takes |
| `proctor_psql` | the command `proctor_pg_reader` runs psql with (`psql`) |
| `proctor_mysql` | the command `proctor_mysql_reader` runs the MySQL or MariaDB client with (`mysql`) |
| `proctor_mongosh` | the command `proctor_mongo_reader` runs mongosh with (`mongosh`) |
| `proctor_cqlsh`, `proctor_cassandra_wait` | the command `proctor_cassandra_reader` runs cqlsh with (`cqlsh`), and how many seconds it tries to log in as the new role (15) |
