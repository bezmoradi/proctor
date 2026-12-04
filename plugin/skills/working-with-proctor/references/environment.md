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

Each script sources the kit from `PROCTOR_KIT_DIR`, which `proctor run` sets, and starts with `. "${PROCTOR_KIT_DIR:?run this from proctor run}/proctor-env.sh"`. `up` starts the application and its fakes on the instance's ports (`proctor_port`), waits until they answer (`proctor_wait_http`, `proctor_wait_tcp`), writes credentials to `PROCTOR_ENV_FILE` with `proctor_env` and the binding to `$PROCTOR_INSTANCE_DIR/binding.yaml`; `down` stops everything `up` started, also after a failed `up`. Keep Compose files and sim route files under `proctor/environments/` (INT-05). The kit's [Functions and variables](../../../../docs/guides/environments.md#functions-and-variables) table lists every helper.

To iterate, run `up` yourself with `proctor kit`, then `proctor run --binding ... --env-file ...`, then `down`: [The environment loop](../SKILL.md#the-environment-loop). Give each instance its own ports, folders, Compose project and database, so `--instances 2` works and `parallel_safe: true` is true ([Parallel instances](../../../../docs/guides/parallel-instances.md)).

## A verification role for each database

A database driver reads as a role or user that can only read the declared objects, never the application's own. `proctor_pg_reader DSN ROLE TABLE...` makes such a PostgreSQL role and prints only its password, which `up` puts in a DSN in `PROCTOR_ENV_FILE` with `proctor_env`, never in the binding; give each instance a role of its own, such as `proctor_reader_$PROCTOR_INSTANCE` ([A read-only database role](../../../../docs/guides/environments.md#a-read-only-database-role)). For MySQL or MariaDB, MongoDB and Cassandra, create the reader in `up` with the grants each driver's section shows ([Drivers for each technology](drivers.md#reading-what-the-application-stored)).

## One-shot jobs

An application that runs once and exits, such as a nightly report or an import, is started by a cli `act` command whose script runs it, and checked by its exit code, its output and what it changed. `proctor_compose_run_logged SERVICE [ARGS...]` runs it with `docker compose run` in the instance's project, passes standard output through to the step, and appends each standard error line to the binding's `app_logs.file`, so the scenario's log check reads it ([One-shot jobs](../../../../docs/guides/environments.md#one-shot-jobs)). Set the command's `timeout` to what the job needs, within `time_limits.max_call` (TIME-13).

## Guarded clients

An application that refuses to call private addresses (an SSRF guard, such as one built on Python's `ipaddress.is_global`) refuses a sim on `127.0.0.1` or a default Compose network. Put the sim alone on a Compose network in `192.88.99.0/24`, which those guards allow; `proctor_fake_subnet` gives each instance a `/28` of it and its addresses. Don't use a documentation range such as `203.0.113.0/24`: `is_global` and similar guards refuse it ([SSRF-guarded clients](../../../../docs/reference/drivers.md#ssrf-guarded-clients), [Addresses for guarded clients](../../../../docs/guides/environments.md#addresses-for-guarded-clients)).

A client that connects to a fixed host on port 443 without honouring `HTTPS_PROXY`, such as an SDK with its own HTTP stack or a pinned connection, can't be faked through the sim's proxy. Point the host's name at the sim instead: run the sim on port 443 with `--tls-name` for each name, give the application a hosts entry per name with `proctor_extra_hosts ADDRESS HOST...` (Compose `extra_hosts`), and make it trust only the sim's CA, such as through `SSL_CERT_FILE` or `REQUESTS_CA_BUNDLE` ([Clients that ignore the proxy](../../../../docs/reference/drivers.md#clients-that-ignore-the-proxy)).

## Docker on macOS

Containers run Linux even on a Mac, so a sim or `proctor-spy` in a container needs the Linux program, not the macOS one on your `PATH`. Take it from the release's `linux-arm64` or `linux-amd64` archive, for the architecture `docker version --format '{{.Server.Arch}}'` prints, keep it in an ignored folder such as `.proctor-sims/`, and mount it read-only into a small image; for a build that isn't a release, cross-build it with `CGO_ENABLED=0 GOOS=linux` ([Simulators in containers](../../../../docs/reference/drivers.md#simulators-in-containers)). `proctor kit` doesn't write Linux sims.

## Watching a subprocess

To check how the application starts another program, such as a command-line tool or an agent it runs, put `proctor-spy` in front of that program in a local run: it records the arguments, the names of the environment variables and whether a secret reached the program, then runs it unchanged. The fs driver reads its records, one JSON file per run of the program, so a scenario can expect `$.json.secret_hits` to be `[]` ([Watching a subprocess](../../../../docs/guides/environments.md#watching-a-subprocess)). The spy changes what runs, so keep it out of the environment an authoritative run checks.

## Faking the clock

To check behavior that depends on time, such as an expiry 40 days later, preload libfaketime into the application's Linux program and set `FAKETIME`: per step for a job a cli command starts, or through a timestamp file for a service that keeps running. It can't reach a static or Go program ([A fake clock for the application](../../../../docs/guides/specifications.md#a-fake-clock-for-the-application)). A page in the browser has its own fake clock, `browser.clock` ([Fake clock](../../../../docs/reference/drivers.md#fake-clock)).

## Safety

Start only what the suite needs, with names of its own, and stop it in `down`. Never point the environment at a shared or production database, broker, cloud account or identity provider; a local emulator or a simulator stands in for each.
