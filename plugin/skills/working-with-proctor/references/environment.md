# Environment

The environment scripts start and stop what a suite runs against. Build them on the environment kit, a POSIX `sh` library that ships with each `proctor` build, so a script holds only what is particular to the project ([Environments](../../../../docs/guides/environments.md)). Links to `docs/` resolve in a checkout of Proctor; elsewhere, read them as [Reading the docs](../SKILL.md#reading-the-docs) says.

## The scripts

Declare them in `proctor.yaml`, as paths under `proctor/`, which makes them protected ([Start the environment from Proctor](../../../../docs/guides/parallel-instances.md#start-the-environment-from-proctor)):

```yaml
# proctor/proctor.yaml
environment:
  prepare: env/prepare.sh
  up: env/up.sh
  down: env/down.sh
```

Each script sources the kit from `PROCTOR_KIT_DIR`, which `proctor run` sets, and starts with `. "${PROCTOR_KIT_DIR:?run this from proctor run}/proctor-env.sh"`. `up` starts the application and its fakes on the instance's ports (`proctor_port`), checks its tools first with `proctor_need TOOL...`, which names every missing one at once and finds Docker Desktop's `docker` on macOS, waits until they answer (`proctor_wait_http`, `proctor_wait_tcp`, or `proctor_wait_cmd` and `proctor_wait_file` for a command's success or a file's arrival; don't hand-roll a loop), writes credentials to `PROCTOR_ENV_FILE` with `proctor_env` and the binding to `$PROCTOR_INSTANCE_DIR/binding.yaml`; `down` stops everything `up` started, also after a failed `up`. Keep Compose files and sim route files under `proctor/environments/` (INT-05). The kit's [Functions and variables](../../../../docs/guides/environments.md#functions-and-variables) table lists every helper.

Start each script with `#!/bin/sh` and make it executable (`chmod +x`, and commit the mode): Proctor runs it as a program, and validation refuses one that isn't (ENV-01). To iterate, start an instance with `proctor env up`, run against it with `proctor run --instance N`, and stop it with `proctor env down`: [The environment loop](../SKILL.md#the-environment-loop). Give each instance its own ports, folders, Compose project and database, so `--instances 2` works and `parallel_safe: true` is true ([Parallel instances](../../../../docs/guides/parallel-instances.md)). Take every port with `proctor_port` before `up` starts anything; when the machine's 20000 range is another project's, move it with `proctor_port_base`, and fit more instances into a range with a smaller `proctor_port_stride` ([Ports and folders](../../../../docs/guides/environments.md#ports-and-folders)).

## A verification role for each database

A database driver reads as a role or user that can only read the declared objects, never the application's own. The kit makes one per database, gives it a new random password on every call, checks it as the driver will, and prints only the password, which `up` puts in a DSN or URI in `PROCTOR_ENV_FILE` with `proctor_env`, never in the binding ([A read-only database role](../../../../docs/guides/environments.md#a-read-only-database-role)). Give each instance its own, such as `proctor_reader_$PROCTOR_INSTANCE`, and make it after the application has made its tables.

| Database | Function | What to know |
|---|---|---|
| PostgreSQL | `proctor_pg_reader DSN ROLE TABLE...` | `proctor_psql` runs psql in a container ([PostgreSQL](../../../../docs/guides/environments.md#postgresql)) |
| MySQL, MariaDB | `proctor_mysql_reader root:$pw USER TABLE...` | `proctor_mysql="proctor_compose exec -T -e MYSQL_PWD db mysql"` (or `mariadb`); the user is `'USER'@'%'`, since the driver connects through the Docker gateway ([MySQL and MariaDB](../../../../docs/guides/environments.md#mysql-and-mariadb)) |
| MongoDB | `proctor_mongo_reader root:$pw USER DATABASE COLLECTION...` | The URI's `authSource` is `DATABASE`; the `mongo` image's health check must ping `$(hostname -i)`, or it passes during the image's init, before the root user exists ([MongoDB](../../../../docs/guides/environments.md#mongodb)) |
| Cassandra | `proctor_cassandra_reader cassandra:cassandra ROLE KEYSPACE.TABLE...` | Turn on `PasswordAuthenticator` and `CassandraAuthorizer` first, and the application must then log in too; size the JVM's heap ([Cassandra](../../../../docs/guides/environments.md#cassandra), [Memory for JVM servers](../../../../docs/guides/environments.md#memory-for-jvm-servers)) |
| SQLite | none | A file per instance under `$PROCTOR_INSTANCE_DIR`, outside the repository ([SQLite files](../../../../docs/guides/environments.md#sqlite-files)) |

An application that doesn't make its own schema needs its migrations applied in `up`, before the reader is made: as the database's admin, with `proctor_compose exec -T` running the database's client on the migration files given on standard input, never the password in an argument, or by the application's own migrate command.

## Services and workers

An application that keeps running can be a service of the instance's Compose project. `proctor_compose_logs SERVICE` follows its log into `$PROCTOR_INSTANCE_DIR/logs/SERVICE.log`, the binding's `app_logs.file` ([Services in Compose](../../../../docs/guides/environments.md#services-in-compose)). A worker has no port to wait on. On Kafka, the driver's `ready_groups` makes the ready check wait until the worker's group is `Stable` with a member ([Consumer groups](../../../../docs/reference/drivers/brokers.md#consumer-groups)); otherwise wait for the line it writes once it consumes, such as after its consumer group joined, with `proctor_wait_log NAME PATTERN` on a process `proctor_start` or `proctor_compose_logs` started, not for one it writes as it starts ([Workers](../../../../docs/guides/environments.md#workers)). `proctor_kafka_up PORT TOPIC...` starts a single-node Kafka for an application on the host and creates its topics ([Kafka](../../../../docs/guides/environments.md#kafka)). `proctor_redis_up PORT SENTINEL_PORT MASTER PASSWORD_ENV` starts Redis with Sentinel and a password it makes up and writes to `PROCTOR_ENV_FILE`, for the redis driver's `password_env` ([Redis with Sentinel](../../../../docs/guides/environments.md#redis-with-sentinel)).

## One-shot jobs

An application that runs once and exits, such as a nightly report or an import, is a Compose service in a profile of its own that the `compose` driver runs once per step, checked by its exit code, its output and what it changed; `up` writes into the binding the project, its Compose files, the variables they interpolate and `images.<service>.built_digest`, and the job's stderr lines go to the binding's `app_logs.file`, so the scenario's log check reads them ([One-shot jobs](../../../../docs/guides/environments.md#one-shot-jobs), [Compose jobs](../../../../docs/reference/drivers/programs.md#compose-jobs)). The same specification runs in authoritative mode without a cli `wrapper`. Set the job's `timeout` to what it needs, within `time_limits.max_call` (TIME-13). A job binds no host folder (COMPOSE-03): give it files through a named volume a `setup` service fills, bring out what it writes with its `outputs` ([Job outputs](../../../../docs/reference/drivers/programs.md#job-outputs)), and give it `start: true` when a step must start it and other steps run while it does ([Started jobs](../../../../docs/reference/drivers/programs.md#started-jobs)).

## Guarded clients

An application that refuses to call private addresses (an SSRF guard, such as one built on Python's `ipaddress.is_global`) refuses a sim on `127.0.0.1` or a default Compose network. Put the sim alone on a Compose network in `192.88.99.0/24`, which those guards allow; `proctor_fake_subnet` gives each instance a `/28` of it and its addresses. Don't use a documentation range such as `203.0.113.0/24`: `is_global` and similar guards refuse it ([SSRF-guarded clients](../../../../docs/reference/drivers/fakes.md#ssrf-guarded-clients), [Addresses for guarded clients](../../../../docs/guides/environments.md#addresses-for-guarded-clients)).

A client that connects to a fixed host on port 443 without honouring `HTTPS_PROXY`, such as an SDK with its own HTTP stack or a pinned connection, can't be faked through the sim's proxy. Point the host's name at the sim instead: run the sim on port 443 with `--tls-name` for each name, give the application a hosts entry per name with `proctor_extra_hosts ADDRESS HOST...` (Compose `extra_hosts`), and make it trust only the sim's CA, such as through `SSL_CERT_FILE` or `REQUESTS_CA_BUNDLE` ([Clients that ignore the proxy](../../../../docs/reference/drivers/fakes.md#clients-that-ignore-the-proxy)).

## Docker on macOS

Containers run Linux even on a Mac, so a sim or `proctor-spy` in a container needs the Linux program, not the macOS one on your `PATH`. Take it from the release's `linux-arm64` or `linux-amd64` archive, for the architecture `docker version --format '{{.Server.Arch}}'` prints, keep it in an ignored folder such as `.proctor-sims/`, and mount it read-only into a small image; for a build that isn't a release, cross-build it with `CGO_ENABLED=0 GOOS=linux` ([Simulators in containers](../../../../docs/reference/drivers/fakes.md#simulators-in-containers)). `proctor kit` doesn't write Linux sims.

## Watching a subprocess

To check how the application starts another program, such as a command-line tool or an agent it runs, put `proctor-spy` in front of that program in a local run: it records the arguments, the names of the environment variables and whether a secret reached the program, then runs it unchanged. The fs driver reads its records, one JSON file per run of the program, so a scenario can expect `$.json.secret_hits` to be `[]` ([Watching a subprocess](../../../../docs/guides/environments.md#watching-a-subprocess)). The spy changes what runs, so keep it out of the environment an authoritative run checks.

## Faking the clock

To check behavior that depends on time, such as an expiry 40 days later, preload libfaketime into the application's Linux program and set `FAKETIME`: per step for a job a cli command starts, or through a timestamp file for a service that keeps running. It can't reach a static or Go program ([A fake clock for the application](../../../../docs/guides/specifications.md#a-fake-clock-for-the-application)). A page in the browser has its own fake clock, `browser.clock` ([Fake clock](../../../../docs/reference/drivers/browser.md#fake-clock)).

## Safety

Start only what the suite needs, with names of its own, and stop it in `down`. Never point the environment at a shared or production database, broker, cloud account or identity provider; a local emulator or a simulator stands in for each.
