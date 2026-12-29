# Environment

The environment scripts start and stop what a suite runs against. Write them in plain POSIX `sh`, with no library: they are usually a few lines ([Environments](../../../../docs/guides/environments.md)). [The skill of your release](../SKILL.md#the-skill-of-your-release) says where the links to `docs/` lead.

## The scripts

Declare them in `proctor.yaml`, as paths under `proctor/`, which makes them protected ([Start the environment from Proctor](../../../../docs/guides/environments.md#start-the-environment-from-proctor)):

```yaml
# proctor/proctor.yaml
environment:
  prepare: env/prepare.sh
  up: env/up.sh
  down: env/down.sh
```

`up` checks every tool it needs first and names all the missing ones at once, starts the application and its fakes as a Compose project named `$PROCTOR_INSTANCE_NAME` on ports derived from `PROCTOR_INSTANCE`, with `docker compose up --wait` and a health check on every long-running service, waits with a deadline for anything on the host until it answers, writes secrets to `PROCTOR_ENV_FILE` as `NAME=value` lines before anything can print them, and writes the binding to `$PROCTOR_INSTANCE_DIR/binding.yaml` whole, under another name renamed into place; `down` derives the same names and stops everything `up` started, also after a failed `up` ([A pair of scripts](../../../../docs/guides/environments.md#a-pair-of-scripts-for-your-machine-and-ci)). The same pair runs in CI, from the base commit: there the workflow passes the image it built with `--environment-var`, so `up` builds from `PROCTOR_CHECKOUT` only when nothing passed one and it runs in that checkout, names its own files from `$(dirname "$0")`, and reads no other variable. Keep Compose files and simulator route files under `proctor/environments/` (INT-05).

Start each script with `#!/bin/sh` and make it executable (`chmod +x`, and commit the mode): Proctor runs it as a program, and validation refuses one that isn't (ENV-01). To iterate, start an instance with `proctor env up`, run against it with `proctor run --reuse-instance N`, and stop it with `proctor env down`: [The environment loop](../SKILL.md#the-environment-loop). When a run says that getting the environment ready took longer than the scenarios, let the script it names build only what changed and build separate parts side by side; it must still notice every change ([When getting ready is the slow part](../../../../docs/guides/environments.md#when-getting-ready-is-the-slow-part)). Give each instance its own ports, folders, Compose project and database, so `instances.max` above 1 is true and a plain `proctor run` shares a long suite among several instances ([Parallel instances](../../../../docs/guides/parallel-instances.md)). When the machine's 20000 range is another project's, move the base of the ports in `up` and `down` alike.

## A verification role for each database

A database driver reads as a role or user that can only read the declared objects, never the application's own. `up` makes it after the application has made its tables, with a password it makes up and writes to `PROCTOR_ENV_FILE` before the database's client sees it, running the client in the database's container with the statements and the password on standard input, never as an argument; the DSN or URI goes into `PROCTOR_ENV_FILE` too, never into the binding ([A read-only database role](../../../../docs/guides/environments.md#a-read-only-database-role)). Instances that share one server need one each, such as `proctor_reader_$PROCTOR_INSTANCE`.

| Database | What to know |
|---|---|
| PostgreSQL | `CREATE ROLE ... LOGIN NOSUPERUSER ...`, then `CONNECT`, `USAGE` on the schema and `SELECT` on each table; on PostgreSQL 14 and older revoke `CREATE` on `public` from `PUBLIC` ([PostgreSQL](../../../../docs/guides/environments.md#postgresql)) |
| MySQL, MariaDB | The user is `'USER'@'%'`, since the driver connects through the Docker gateway; run the client with the root password in `MYSQL_PWD` (`mariadb` for MariaDB's image) ([MySQL and MariaDB](../../../../docs/guides/environments.md#mysql-and-mariadb)) |
| MongoDB | The URI's `authSource` is the user's database; give the `mongo` image's server a port other than 27017 with `command`, and give that port to every `mongosh` run in the container, the health check included: the image's temporary server for the init uses 27017, so a check there passes before the root user exists, and the final server can find the port still taken ([MongoDB](../../../../docs/guides/environments.md#mongodb)) |
| Cassandra | Turn on `PasswordAuthenticator` and `CassandraAuthorizer` first, and the application must then log in too; size the JVM's heap ([Cassandra](../../../../docs/guides/environments.md#cassandra), [Memory for JVM servers](../../../../docs/guides/environments.md#memory-for-jvm-servers)) |
| SQLite | A file per instance under `$PROCTOR_INSTANCE_DIR`, outside the repository ([SQLite files](../../../../docs/guides/environments.md#sqlite-files)) |

An application that doesn't make its own schema needs its migrations applied in `up`, before the reader is made: as the database's admin, with `docker compose exec -T` running the database's client on the migration files given on standard input, never the password in an argument, or by the application's own migrate command.

## Services and workers

An application that keeps running can be a service of the instance's Compose project. `docker compose logs --follow --no-color --no-log-prefix SERVICE`, started in the background into a file of the instance's folder, gives the binding's `app_logs.file` ([Services in Compose](../../../../docs/guides/environments.md#services-in-compose)). A worker has no port to wait on. On Kafka, the driver's `ready_groups` makes the ready check wait until the worker's group is `Stable` with a member ([Consumer groups](../../../../docs/reference/drivers/brokers.md#consumer-groups)); otherwise wait for the line it writes once it consumes, such as after its consumer group joined, in its log, not for one it writes as it starts. On Kafka, `up` creates every topic, with the broker's automatic topic creation off ([Workers](../../../../docs/guides/environments.md#workers)).

## One-shot jobs

An application that runs once and exits, such as a nightly report or an import, is a Compose service in a profile of its own that the `compose` driver runs once per step, checked by its exit code, its output and what it changed; `up` writes into the binding the project, its Compose files, the variables they interpolate and `images.<service>.built_digest`, and the job's stderr lines go to the binding's `app_logs.file`, so the scenario's log check reads them ([One-shot jobs](../../../../docs/guides/environments.md#one-shot-jobs), [Compose jobs](../../../../docs/reference/drivers/programs.md#compose-jobs)). The same specification runs in authoritative mode without a cli `wrapper`. Set the job's `timeout` to what it needs, within `time_limits.max_call` (TIME-13). A job binds no host folder (COMPOSE-03): give it files through a named volume a `setup` service fills, bring out what it writes with its `outputs` ([Job outputs](../../../../docs/reference/drivers/programs.md#job-outputs)), and give it `start: true` when a step must start it and other steps run while it does ([Started jobs](../../../../docs/reference/drivers/programs.md#started-jobs)).

## Guarded clients

An application that refuses to call private addresses (an SSRF guard, such as one built on Python's `ipaddress.is_global`) refuses a simulator on `127.0.0.1` or a default Compose network. Put the simulator alone on a Compose network in `192.88.99.0/24`, which those guards allow, a `/28` of it for each instance. Don't use a documentation range such as `203.0.113.0/24`: `is_global` and similar guards refuse it ([SSRF-guarded clients](../../../../docs/reference/drivers/fakes.md#ssrf-guarded-clients)).

A client that connects to a fixed host on port 443 without honouring `HTTPS_PROXY`, such as an SDK with its own HTTP stack or a pinned connection, can't be faked through the simulator's proxy. Point the host's name at the simulator instead: run the simulator on port 443 with `--tls-name` for each name, give the application a hosts entry per name (Compose `extra_hosts`), and make it trust only the simulator's CA, such as through `SSL_CERT_FILE` or `REQUESTS_CA_BUNDLE` ([Clients that ignore the proxy](../../../../docs/reference/drivers/fakes.md#clients-that-ignore-the-proxy)).

## Docker on macOS

Containers run Linux even on a Mac, so a simulator or `proctor-spy` in a container needs the Linux program, not the macOS one on your `PATH`. In `up`, before the first `docker compose` command, `export SIMS_DIR="$(proctor sims download --platform "linux/$(docker version --format '{{.Server.Arch}}')")"` and mount `${SIMS_DIR:?}/proctor-sim` (or `proctor-spy`) read-only into a small image. The command prints only the path of a folder whose programs match the SHA-256 `proctor` holds: beside `proctor` on a Linux release of that architecture or a `scripts/build.sh` build, otherwise a folder in your cache it downloads the release's programs into once and checks on every call. No folder in the repository and no variable for the user to set ([Simulators in containers](../../../../docs/reference/drivers/fakes.md#simulators-in-containers)).

In a folder shared with the Mac, a container could still write to a folder with mode `555`, so a scenario about a read-only file fails there and passes on Linux: keep such files in a named volume or in the image ([Compare your machine with the pipeline](../../../../docs/guides/any-machine.md#compare-your-machine-with-the-pipeline)).

## Watching a subprocess

To check how the application starts another program, such as a command-line tool or an agent it runs, put `proctor-spy` in front of that program in a local run: it records the arguments, the names of the environment variables and whether a secret reached the program, then runs it unchanged. It appends one JSON line per run to the file `PROCTOR_SPY_FILE` names, and a fake driver of mode `spy` reads them, so a scenario can expect `"$.entries[0].secret_hits"` to be `[]` ([Programs the application starts](../../../../docs/reference/drivers/fakes.md#programs-the-application-starts)). The spy changes what runs, so keep it out of the environment an authoritative run checks.

## Faking the clock

To check behavior that depends on time, such as an expiry 40 days later, preload libfaketime into the application's Linux program and set `FAKETIME`: per step for a job a cli command starts, or through a timestamp file for a service that keeps running. It can't reach a static or Go program ([A fake clock for the application](../../../../docs/guides/specifications.md#a-fake-clock-for-the-application)). A page in the browser has its own fake clock, `browser.clock` ([Fake clock](../../../../docs/reference/drivers/browser.md#fake-clock)).

## Safety

Start only what the suite needs, with names of its own, and stop it in `down`. Never point the environment at a shared or production database, broker, cloud account or identity provider; a local emulator or a simulator stands in for each.
