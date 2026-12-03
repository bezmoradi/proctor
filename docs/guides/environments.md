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

## What the kit needs

A POSIX `sh` (dash, bash, BusyBox ash and macOS's `sh` work), `awk`, `sed`, `od`, `mktemp`, `tr` and `date +%s`; `setsid` or `perl` for `proctor_start`; `ps` where there is no `/proc`; `curl` for waiting on HTTP and for the AWS functions; `bash`, `nc` or `python3` for TCP; and Docker with Compose v2 for the recipes.

## Functions and variables

| Name | What it does |
|---|---|
| `proctor_start NAME PROGRAM [ARGS...]`, `proctor_stop NAME`, `proctor_stop_all` | [Processes](#processes) |
| `proctor_wait_tcp`, `proctor_wait_http` | [Waiting until it answers](#waiting-until-it-answers) |
| `proctor_env NAME VALUE`, `proctor_yaml VALUE`, `proctor_write FILE`, `proctor_random [BYTES]` | [Credentials and the binding](#credentials-and-the-binding) |
| `proctor_port OFFSET`, `proctor_instance_dir [PATH]` | [Ports and folders](#ports-and-folders) |
| `proctor_compose_up FILE...`, `proctor_compose ARGS...` | [Compose](#compose) |
| `proctor_aws_up`, `proctor_aws_use`, `proctor_aws_check`, `proctor_aws_call` | [A local AWS emulator](#a-local-aws-emulator) |
| `proctor_redis_up` | [Redis with Sentinel](#redis-with-sentinel) |
| `proctor_say MESSAGE`, `proctor_fail MESSAGE` | print `proctor kit: MESSAGE` on stderr; `proctor_fail` then exits 1 |
| `proctor_kit_version` | prints the version of the build the kit came from |
| `proctor_port_base`, `proctor_port_stride` | 20000 and 100: where instance 1's ports start, and how many each instance has |
| `proctor_wait_seconds` | the default deadline of a wait (60) and of a Compose start (120) |
| `proctor_stop_grace` | seconds between SIGTERM and SIGKILL (10) |
| `proctor_wait_cacert` | the PEM file an `https` wait trusts |
| `proctor_aws_account` | the emulator's account, `000000000000` |
