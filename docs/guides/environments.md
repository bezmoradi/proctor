# Environments

The environment scripts `prepare`, `up` and `down` start and stop what a suite runs against. They are programs of your own, usually a few lines of POSIX `sh`: Proctor gives them the instance's number, name and folder and a file for credentials, and reads the [binding](../reference/configuration.md) `up` writes. This page says how Proctor runs them and how to write them; [Parallel instances](parallel-instances.md) adds what changes when one run starts several copies at once. [`examples/environment/`](../../examples/environment/README.md) is a whole environment: a local AWS emulator with a table, and a stand-in service, on one instance or two.

In short:

1. Name the scripts in `proctor.yaml`, `environment: { up: env/up.sh, down: env/down.sh }`, start each with `#!/bin/sh` and make it executable (ENV-01).
2. Make `up` start what the suite runs against, with names and ports taken from `PROCTOR_INSTANCE`, wait until it answers, write secrets to `PROCTOR_ENV_FILE`, and write the binding to `$PROCTOR_INSTANCE_DIR/binding.yaml`.
3. Make `down` stop everything `up` started, and succeed when nothing, or only part, is up.
4. While you work, keep an instance up with `proctor env up` and run against it with `proctor run --reuse-instance 1` ([Keep an environment up](#keep-an-environment-up)).
5. In CI, the same scripts run from the base commit ([A pair of scripts for your machine and CI](#a-pair-of-scripts-for-your-machine-and-ci)).

## Start the environment from Proctor

```yaml
# proctor/proctor.yaml
environment:
  prepare: env/prepare.sh
  up: env/up.sh
  down: env/down.sh
```

- `up` and `down` are required, `prepare` is optional; each is a path under `proctor/`, protected and hashed like the rest of it (ENV-01). Proctor runs each as a program, not through a shell, so it must start with a `#!` line, such as `#!/bin/sh` or `#!/usr/bin/env bash`, and be executable: `chmod +x proctor/env/*.sh` and commit the bit (Git mode 100755), or `git update-index --chmod=+x FILE` where the file system can't keep it. `validate`, `run` and `mutate` refuse one that isn't (ENV-01), reading the mode from the working tree, or from the commit with `validate --commit` and `run --authoritative`. Keep a YAML file the scripts read, such as a Compose file, under `proctor/environments/`: any other YAML file under `proctor/` must be a specification the manifest lists (INT-05).
- `up` writes the instance's [binding](../reference/configuration.md) to `$PROCTOR_INSTANCE_DIR/binding.yaml`, where Proctor reads it.
- `instances.max` above 1 lets one run start several copies ([Parallel instances](parallel-instances.md#allow-more-than-one-instance)).

`proctor run` then runs `prepare` once, `up` for each instance, the specifications, and `down` for each instance whose `up` was started, also when the run fails, errors or is interrupted. Every run starts the environment this way, a local one with the working tree's scripts, an [authoritative run](ci-github.md) with the base commit's, and so does every `proctor mutate`: a local run of a configuration without `environment` is refused (exit 3, ENV-08).

[`proctor init`](../reference/cli.md) writes a pair to start from: `proctor/env/up.sh` starts nothing and writes the binding for an application already running at its `--base-url`, and `proctor/env/down.sh` does nothing. That is enough to check an application you start yourself; when each run should start its own, and before a CI job or `proctor mutate` can use them, make them start and stop it, as [the pair below](#a-pair-of-scripts-for-your-machine-and-ci) does.

### What the scripts get

Each script runs from the repository root, or in an [authoritative run](ci-github.md#the-environment-from-the-base-commit) from a copy of the base commit's files, with its output in a log file, never on the terminal, and with these variables in place of any of the same name in Proctor's own environment:

| Variable | Value |
|---|---|
| `PROCTOR_INSTANCE` | the instance's number, from 1 |
| `PROCTOR_INSTANCES` | how many instances this run starts; for an instance a local run [adds later](parallel-instances.md#how-many-instances), how many it has started with this one |
| `PROCTOR_INSTANCE_NAME` | `<name>-<number>`, such as `shop-01`, where `<name>` is `project` in lower case with every other character run as one `-`, at most 40 characters, and `<number>` is the instance's number in two digits, so every instance's name has the same length (feature `instance.fixed_width`) |
| `PROCTOR_INSTANCE_DIR` | the instance's own folder, mode 0700, emptied when the instance starts, for its binding, logs and state; the script may empty it itself, since Proctor keeps nothing in it |
| `PROCTOR_ENV_FILE` | an empty file, mode 0600, outside `PROCTOR_INSTANCE_DIR`, for `NAME=value` lines such as credentials, which Proctor looks up before the environment when it loads the binding, as `mutate` does; it is deleted after `down`, and when it can't be, the run exits 2 and names it, so you can delete it by hand |
| `PROCTOR_SHARED_DIR` | the checkout's shared folder, mode 0700, which stays from run to run, for what every instance and every later run can reuse, such as a download cache (below) |
| `PROCTOR_RUN_DIR` | for `prepare` and `up`, a folder of this run alone, mode 0700 and empty when the run starts, for what `prepare` hands to the `up` scripts, such as the program it built; no other run changes it while this one goes on, and it stays until another run takes the same number (feature `environment.run_dir`) |
| `PROCTOR_CHECKOUT` | the checkout under test, the repository root: the folder the script runs in, except in an authoritative run, whose scripts run in the base commit's copy and reach the tested files only through this variable (feature `environment.checkout`) |

`prepare` gets only `PROCTOR_INSTANCES`, `PROCTOR_SHARED_DIR`, `PROCTOR_RUN_DIR` and `PROCTOR_CHECKOUT` of these, runs under a lock so two runs of the project never prepare at once (one that has to wait says so once on stderr, and again when the wait is over, and those that wait go in the order they came), and logs to its checkout's `prepare.log` (below): build shared images or fill a download cache there, so the `up` scripts, which run at the same time, don't race on them. `PROCTOR_SHARED_DIR` is `shared/` in the checkout's folder (below), so two checkouts never share it, and Proctor makes it and never empties it, so it survives runs: keep there what makes the next run faster, with a stamp of what it was made from, such as the SHA-256 of a lock file, so `prepare` can skip work that is already done (feature `environment.shared_dir`). Let `prepare` write it and `up` and `down` only read it, and write a file whole and rename it into place, since a second run of the checkout can prepare while the first one's instances read it. Delete the folder whenever no run of the checkout is going, to start afresh; the next `prepare` fills it again, and the system may clear `$TMPDIR` too.

The system clears `$TMPDIR` a file at a time: macOS deletes files there that haven't been used for a few days and keeps their folders. A Go module cache kept there (`GOMODCACHE`) can then hold a module's folder without its files, and `go` fails with `module … found, but does not contain package`, while Go's module index in the build cache (`GOCACHE`) still describes the files that went. Keep `GOMODCACHE` and `GOCACHE` side by side in the shared folder, and to recover, delete both, after `chmod -R u+w` on the module cache, which Go makes read-only; `GODEBUG=goindex=0` turns the index off if only the module cache can be deleted.

### Logs, numbers and what is left running

`up` and `down` log to `up.log` and `down.log` in `$TMPDIR/proctor-instances/<name>/<number>/`, with the number in two digits as in the instance's name, such as `01/`, which also holds the instance's folder, `state/`, and stays after the run until the instance's number is used again. Proctor marks the number's folder before `up` and clears the mark after a `down` that succeeds. When a run takes a number whose mark is still there, because the run before was killed, the machine stopped, or its `down` failed, Proctor first runs `down` with the old folder and the same variables, so `down` still finds what `up` recorded there, such as process ids, and only then empties the folder; that `down` logs to `recover.log`, and the run's `Instance:` line says it ran. A `mutate` run also runs `down` first on a marked number, and marks the number before each copy's `up` as a run does ([How mutate runs the environment's scripts](mutation-testing.md#how-mutate-runs-the-environments-scripts)). `--up-timeout` (default 45m, for `prepare` too) and `--down-timeout` (10m) bound them; a script that overruns has its process group stopped, and the run says which limit it hit, such as `the up script timed out after 45m (--up-timeout)`. `up` and `down` run in one process group that Proctor holds open for the instance's whole run, so its number can't be given to anyone else's processes. After `down`, Proctor stops whatever is still in it, such as a server `up` started with `&` that `down` didn't stop (SIGTERM, then SIGKILL after 5 seconds), and the `Instance:` line and the report's `left_running` name each one. A process started with `setsid`, a daemon that leaves its session, and containers, which the container engine runs, aren't in the group: `down` must stop those itself. Unlike drivers, the scripts run in Proctor's own session, so in a local run started from a terminal a script, or a program it starts, can open the terminal (`/dev/tty`), such as `ssh` or `sudo` asking for a password, and is stopped when it reads from it until its timeout; in CI the open fails. Give such programs what they need without asking, such as `ssh -o BatchMode=yes` or `sudo -n`.

Instance folders live under `$TMPDIR/proctor-instances/<name>/`. Each run locks the numbers it uses there for as long as it runs, lowest free first, from 1 to [`instances.max`](parallel-instances.md#allow-more-than-one-instance): a lone run gets 1 to N, and a second run started meanwhile gets the next free numbers, and a run without `--instances` makes do with those that are free; when there are too few, it [waits or is refused](parallel-instances.md#when-no-number-is-free). A number [kept up](#keep-an-environment-up) isn't free. The numbers, and the `prepare` lock, belong to the project for every run on the machine with the same `TMPDIR`, so two checkouts of one repository, such as Git worktrees, never get the same number, whose ports and names their scripts would share; runs with different `TMPDIR` values can ([Several checkouts at once](parallel-instances.md#several-checkouts-at-once)). What belongs to one checkout, `prepare.log` and the shared folder `shared/`, lives in `$TMPDIR/proctor-instances/<name>/checkouts/<checkout>/`, where `<checkout>` is the first 16 hexadecimal digits of the SHA-256 of the repository root's real path, the file `checkout` in it holds that path, and `last-used` the time a command last used the folder. When a run, `proctor env up`, `proctor mutate` or `proctor discover` takes its numbers, `--reuse-instance` and `env up --instance` included, it removes the folder of each checkout whose recorded path no longer exists, such as a deleted Git worktree, or that nothing used for 14 days, so its next run prepares afresh, unless an instance kept up names that checkout. A folder without `last-used` counts as used when a run first sees it. For a checkout that still exists, it also keeps the folder while an instance left up, whose `down` hasn't run, may belong to it, and when it can't read `last-used`, and says so. It keeps a folder whose `checkout` record it can't read, so a folder without a `checkout` file, written by an earlier release, stays until you delete it, and one another run of the project is using, and it removes none when it can't read a kept instance's record. A folder it can't remove is named on stderr, and the run goes on (features `instance.prune_checkouts` and `instance.prune_unused`). `proctor mutate` takes one number the same way, and passes `PROCTOR_INSTANCE`, `PROCTOR_INSTANCES` and `PROCTOR_INSTANCE_NAME` to the scripts. Scripts, slots and `--instances` need a Unix system.

When `prepare`, `up` or `down` fails, the terminal says so once for `prepare`, which runs once for all instances (`ERROR prepare: no instance started, because …`), and per instance for `up` and `down`, each with the path of its log and its last 20 lines, each cut at 240 bytes. Before it shows them, Proctor replaces with `[redacted]` the credentials and secrets the run knows, the value of each of its own environment variables with a [sensitive name](../security-model.md#what-proctor-enforces), and, for `up` and `down`, every value in `PROCTOR_ENV_FILE`: the text after the first `=` of each line, or the whole line, also when the file isn't valid. A value of several lines is one `[redacted]`. The report has the same lines in the script's `log_tail` (see [Instances in the report](../reference/reports.md#instances)).

### Clear what unused checkouts keep

Each checkout of a project, such as a Git worktree, keeps its `shared/` folder, which can hold hundreds of megabytes. Runs remove the folder of a checkout that is gone or that nothing used for 14 days. To free the space sooner:

```sh
proctor env status                  # each checkout's folder: its size, its path and when it was last used
proctor env clean                   # remove those that nothing used for 72h, and of checkouts that are gone
proctor env clean --unused-for 24h
```

`env clean` looks only at the project it runs in, and keeps the folder of the checkout it runs in, one a run is using and one that belongs to an instance still up (feature `env.clean`). The next run of a cleared checkout prepares afresh. `env status` names a folder whose `checkout` record can't be read and says why; Proctor never removes one.

When less than 5 GiB is free on the disk of these folders, a command that takes an instance number says so on stderr, with how much the project's checkouts keep there (feature `env.little_space_warning`).

### Instance names and folders

Specifications and `proctor.yaml` use the instance's number, name and folder through these references, which Proctor fills in itself; no binding can set them:

| Reference | Value | Where it works |
|---|---|---|
| `${instance.index}` | the instance's number, as in `PROCTOR_INSTANCE` | steps' `with`, expectations, invariants and driver policies |
| `${instance.name}` | the instance's name, as in `PROCTOR_INSTANCE_NAME` | the same places |
| `${instance.dir}` | the instance's own folder, as in `PROCTOR_INSTANCE_DIR` | steps' `with`, expectations, invariants, a cli command's `program` and `dir` (at their start), and `args` and `fixed_env`, and the cli policy's `defaults.dir` (at its start) and `defaults.fixed_env` (feature `instance.dir`); any other driver policy that holds it is refused (exit 3, ENV-01) |

A cli command runs a program in the instance's folder, runs in it, or gets a path in it, through `${instance.dir}` in its policy, `program: ${instance.dir}/bin/app`, `dir: ${instance.dir}/work` or `fixed_env: { HOME: "${instance.dir}/home" }`, and a step names a file there as `${instance.dir}/work/out.txt` (see [CLI checks](../reference/drivers/programs.md#cli-checks)); the report shows the path as it is. Every scenario the instance runs shares the folder, so a scenario that writes there names what it writes with `${run.id}`, as `${instance.dir}/${run.id}`, so no other scenario can leave what it reads. An fs root gets the folder through the binding `up` writes, `drivers: { files: { roots: { work: <the folder> } } }` ([File checks](../reference/drivers/programs.md#file-checks)). A path that `up` gives a cli command goes into the binding as plain text, `drivers: { cli: { values: { WORK_DIR: <the folder> } } }`, or into the command's `fixed_env` as `${instance.dir}`, or the policy's `defaults.fixed_env` for every command at once, all of which work in an [authoritative run](ci-github.md#the-environment-from-the-base-commit) too. Only a secret goes into `PROCTOR_ENV_FILE`, as `NAME=value`, with the binding naming it as `NAME_env: NAME`: Proctor treats every value it reads that way as a secret and hides it as `[redacted]` wherever it appears in the run's output, so a folder given that way also hides every other path that starts with it, such as a `wrapper` in that folder, which `proof wrapper` then shows as `[redacted]/bin/wrapper`.

`proctor mutate` and `proctor discover` fill `${instance.index}`, `${instance.name}` and `${instance.dir}` in for the instance number it takes.

In every authoritative run, the instance's folder is inside Proctor's own `TMPDIR`, which no folder a cli `wrapper` mounts may overlap (MODE-06), so a cli command that runs in a wrapper such as `proctor-sandbox` can't use `${instance.dir}`: a `program` or `dir` there doesn't start (the sandbox exits 125, naming the folder), and a path there in its `args` or `fixed_env` names a folder the command can't see. Give such a command a folder inside the wrapper's `--rw` scratch folder, made by the workflow or by `up` before the first scenario: `dir` as that folder's absolute path, or, for a program that reads the path from a variable, the path in the binding's `values`, the variable in the command's `env` and `--env NAME` in the wrapper. Every scenario of the run shares that folder, so name what a scenario writes there with `${run.id}`, and read what a command wrote through an fs root the binding gives the same folder.

## A pair of scripts for your machine and CI

The same `up` and `down` start the environment for `proctor run` on your machine, for `proctor mutate` and `proctor discover`, and for the authoritative run in CI ([The environment from the base commit](ci-github.md#the-environment-from-the-base-commit)), which runs the base commit's copy of them. This `up` starts the application and its database as a Compose project of the instance's own, on ports of its own, and writes the binding:

```sh
#!/bin/sh
set -eu
umask 077

missing=
for tool in docker od; do
  command -v "$tool" >/dev/null || missing="$missing $tool"
done
[ -z "$missing" ] || { echo "up.sh needs these on PATH:$missing" >&2; exit 1; }

here=$(cd "$(dirname "$0")" && pwd)
port() { echo $((20000 + (PROCTOR_INSTANCE - 1) * 100 + $1)); }
q() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/''/g")"; }
compose() { docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file "$here/../environments/compose.yaml" "$@"; }

if [ -z "${APP_IMAGE:-}" ]; then
  if [ "$(pwd -P)" != "$(cd "$PROCTOR_CHECKOUT" && pwd -P)" ]; then
    echo "up.sh: no APP_IMAGE; the workflow passes it with --environment-var" >&2
    exit 1
  fi
  APP_IMAGE="myapp:$PROCTOR_INSTANCE_NAME"
  docker build --tag "$APP_IMAGE" "$PROCTOR_CHECKOUT"
fi
built=$(docker image inspect --format '{{.Id}}' "$APP_IMAGE")
if [ -n "${APP_BUILT_DIGEST:-}" ] && [ "$built" != "$APP_BUILT_DIGEST" ]; then
  echo "up.sh: $APP_IMAGE is $built, not $APP_BUILT_DIGEST, the image the build job built" >&2
  exit 1
fi

APP_PORT=$(port 0)
DB_PASSWORD=$(od -An -tx1 -N24 /dev/urandom | tr -d ' \n')
export APP_IMAGE APP_PORT DB_PASSWORD
printf 'MYAPP_DB_PASSWORD=%s\n' "$DB_PASSWORD" >>"$PROCTOR_ENV_FILE"
compose up --detach --wait --wait-timeout 120
running=$(docker inspect --format '{{.Image}}' "$(compose ps -q app)")

cat >"$PROCTOR_INSTANCE_DIR/binding.yaml.part" <<YAML
environment: $(q "$PROCTOR_INSTANCE_NAME")
drivers:
  api: { base_url: "http://127.0.0.1:$APP_PORT", user_agent: proctor/1 }
image: { built_digest: "$built", running_digest: "$running" }
YAML
mv -f "$PROCTOR_INSTANCE_DIR/binding.yaml.part" "$PROCTOR_INSTANCE_DIR/binding.yaml"
```

```sh
#!/bin/sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
APP_IMAGE=unused APP_PORT=0 DB_PASSWORD=unused \
  docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file "$here/../environments/compose.yaml" \
  down --volumes --remove-orphans
```

- **What it tests.** In CI a build job builds the application from the tested commit, and the workflow passes the image and its ID with `--environment-var APP_IMAGE=… --environment-var APP_BUILT_DIGEST=…`. On your machine and under `mutate` nothing passes them, so `up` builds the image from `PROCTOR_CHECKOUT`, the copy under test: `proctor run` tests the working tree, and `APP_IMAGE=myapp:dev proctor run` an image you built. It builds only when it runs in that copy. In CI it runs in the base commit's copy, so a workflow that forgot `APP_IMAGE` fails instead of building the pull request's code on the verify job's host.
- **Its files and variables.** It names its own files from `$(dirname "$0")`, which is the copy Proctor makes in CI, and the tested files from `PROCTOR_CHECKOUT`. In CI it gets only a few of the job's variables and the `--environment-var` values ([The environment from the base commit](ci-github.md#the-environment-from-the-base-commit)), so it reads nothing else from its environment.
- **Names and ports.** Everything two instances could share is derived from `PROCTOR_INSTANCE` or `PROCTOR_INSTANCE_NAME`: the Compose project, so a docker driver's `scope` can name it ([Give each instance its own state](parallel-instances.md#give-each-instance-its-own-state)), the image tag, and the ports, 100 per instance from 20000, so instance 1 has 20000 to 20099 and instance 2 20100 to 20199. Move the base when another project on the machine uses that range. `down` derives the same names, so it needs no record of what `up` did; it sets every variable the Compose file requires, with any value, since `down` only reads the project's name and services.
- **`down` always runs.** Proctor runs `down` whenever `up` was started, also after `up` failed halfway, and runs it again with the same folder when an earlier run was killed before its `down` ([Logs, numbers and what is left running](#logs-numbers-and-what-is-left-running)), so it must succeed when nothing, or only part, is up: `docker compose down` on a project that doesn't exist does. Containers aren't in the process group Proctor stops after `down`, so `down` must stop them itself.
- **Leave `PROCTOR_INSTANCE_DIR` to Proctor.** It empties the folder before the number's next `up`, so `down` needn't remove what is in it. A `down` that does can fail with `rm: ...: Directory not empty`: a program that a scenario started in a session of its own, such as one under `tmux`, isn't in the process group Proctor stops at the scenario's end, and can still be saving a file. When `down` must remove something, have it stop such a program and wait until it has ended first.
- **Credentials.** `PROCTOR_ENV_FILE` takes `NAME=value` lines: the value as it is, with no quoting, since Proctor takes everything after the first `=`, and no line break. Proctor hides every value of the file in the lines of the scripts' logs it shows and in the report, so write a secret there before anything can print it, as `up` writes the database's password before Compose starts; the binding names such a variable with `<key>_env`. A value that isn't secret, such as a path, goes into the binding as plain text.
- **The binding.** It is YAML, so `q` quotes a value from outside the script as a single-quoted scalar, doubling each `'`; a value with a line break has no place in it. Write the binding whole under another name and rename it into place, so a reader never sees half of it; `umask 077` keeps it, like every file the script makes, to its owner. Its `image` names what the run tests, the running digest read from the started container: an authoritative run refuses a binding without it, or whose two digests differ (REP-11).
- **Tools.** Check every tool the scripts need first and name all the missing ones at once, as `up` does, so a machine short of three tools learns it in one run. On macOS, a script that Proctor runs from an editor or an agent can get a shorter `PATH` than a terminal, without `/Applications/Docker.app/Contents/Resources/bin`, where Docker Desktop keeps `docker`: add it to `PATH` in the script when `docker` isn't found.

An authoritative run runs the base commit's copy of these scripts ([The environment from the base commit](ci-github.md#the-environment-from-the-base-commit)), so CI runs the scripts you run. The [reference workflow](../../examples/github/README.md) runs a pair like this one, with identities from a stand-in identity provider, and Proctor's own CI runs it against a small application on every pull request.

## Keep an environment up

While you write specifications or scripts, start an instance once, so a failing scenario leaves it up to look at, and run against it as often as needed; the scripts run exactly as `proctor run` runs them, with nothing to set by hand:

```sh
proctor env up                      # prepare, then up for the lowest free number, left up
proctor validate --reuse-instance 1 # validate with instance 1's binding and values, as run does before it sends anything
proctor run --reuse-instance 1      # the scenarios against instance 1, without prepare, up or down
proctor env status                  # the project's instances that are up
proctor env down                    # down for each instance this checkout keeps up
```

- `proctor env up` runs the scripts as `proctor run` does: the same numbers, folders, variables, logs, process group, limits (`--up-timeout`, `--down-timeout`) and `down` first on a number whose last run never ran its own. `--instance N` asks for number N, from 1 to `instances.max` (exit 3, ENV-02 above it); without it, `env up` takes the lowest free number up to `instances.max`, and is refused when none is free (exit 3, ENV-02), naming the instances that hold them. When `up` succeeds and its `PROCTOR_ENV_FILE` and binding can be read, it records the instance as kept up (`kept.json` in the number's folder), prints its folder (`Folder:`), which holds its logs and state, the binding its `up` wrote (`Binding:`), and the commands to validate and run against it and stop it, and exits 0. Otherwise it runs `down` and exits as a run would: 2 when a script fails, the case where a run's scenarios are NOT_RUN `instance_not_started`, and 3 when the binding can't be read. [An interrupt](../reference/cli.md#how-an-interrupt-ends-a-command) before the instance is kept up stops `prepare` or `up`, runs `down`, prints `ABORTED` and exits 2; so does output that can't be written, also later. A number already kept up is refused (exit 3, ENV-06), and one a run holds exits 2.
- `proctor run --reuse-instance N` runs the selected specifications against kept-up instance N, with its binding, its `PROCTOR_ENV_FILE` and its `${instance.index}`, `${instance.name}` and `${instance.dir}`, and locks its number while it runs; the instance stays up. Proctor doesn't build or start anything again, so the instance may not be running the checkout's current code: the output says so on the `Instance:` line, or with `--brief` on a `PROCTOR NOTE:` line, and [`proctor report verdict`](ci-github.md#the-verdict) refuses the report. Finish with a plain `proctor run`. A number that isn't kept up is refused (exit 3, ENV-06), and one another run holds exits 2. It doesn't go with `--instances`, `--authoritative`, `--up-timeout` or `--down-timeout` (exit 3, ENV-06).
- `proctor discover --reuse-instance N` runs the campaign against kept-up instance N, without `prepare`, `up` or `down`, so trying a changed campaign doesn't wait for the scripts (feature `discover.reuse_instance`). It locks the number, leaves the instance up, says so on the `Instance:` line, and is refused with `--up-timeout` or `--down-timeout` and for a number that isn't kept up (exit 3, ENV-06). The campaign still runs from a copy of your files without the ignored ones, so what `up` built into an ignored folder isn't there: have it put what a step needs in `PROCTOR_INSTANCE_DIR`. The reference of a campaign with `differential` still starts its own, without `prepare`: its `up` gets the kept instance's `PROCTOR_RUN_DIR`. The instance runs the code it was started with: after changing the application, run `proctor env down` and `proctor env up` first.
- `proctor validate --reuse-instance N` also starts the drivers with kept-up instance N's binding, its `PROCTOR_ENV_FILE` and its `${instance.*}` values, as `run` does before it sends anything, so it checks the binding and what depends on the machine without contacting the application; it doesn't lock the number. A number that isn't kept up, or a configuration without `environment`, is refused (exit 3, ENV-06), and it doesn't go with `--commit` (exit 3, ENV-06).
- A kept number stays taken: `run`, `mutate`, `discover` and `env up` skip it, and a run that can't get enough numbers says how many are kept.
- `proctor env down` runs `down` for each instance this checkout keeps up, or with `--instance N` for that one, kept up or left up by a run that never ran its `down`, from any checkout of the project. It then stops what is left in that `down`'s process group, clears the mark and deletes `PROCTOR_ENV_FILE`. With nothing kept up it says so and exits 0; a `down` that fails exits 2 and leaves the number marked, so the next run on it runs `down` first. A kept instance whose record can't be read exits 2 too, naming the instance: stop it with `--instance N` if this checkout started it.
- `proctor env status` lists the project's instances that are kept up (since when, from which checkout, and the command to run against it), left up by a run that never ran `down`, or held by a run now, and what each [checkout keeps](#clear-what-unused-checkouts-keep).
- `env up`, `env down`, `env status` and `env clean` take `--json` for a script or an agent, which prints [the env report](../reference/reports.md#the-env-report) instead of these lines.
- Proctor holds an instance's process group only while a command runs. A process `up` started with `&` that still runs when `env up` ends keeps running, and the `Instance:` line names it; `down` must stop it, since Proctor can't once it has let the group go. [Processes on the host](#processes-on-the-host) shows how.

### When getting ready is the slow part

Above its result, a local run says where the time went, and its report has the same numbers as `instances.timing`:

```text
Time: 2.1s checking the suite, 1m12s preparing, 3s starting, 41s waiting for other runs, 9s on scenarios
```

- `checking the suite` is Proctor's own part: reading and checking every specification, and asking the drivers about their steps.
- `preparing` is the `prepare` script. `starting` is the `up` script and `on scenarios` the scenarios with their drivers and fixtures, both of the slowest instance.
- `waiting for other runs` is no script's fault: another run held `prepare` or the instance numbers.

A part that took no time or didn't run, such as `prepare` with `--reuse-instance`, is left out. With `--brief` the line appears only when everything before the scenarios took longer than they did, and more than 10 seconds.

When `prepare` and `up` alone took that long, the run also names the slowest script on stderr, with `--brief` and `--json` too. It is only a hint: the result and the exit code stay the same. To make such a run shorter:

- **Build only what changed.** Give the build a cache that stays between runs: a compiler's own cache, a layer cache for an image, or a folder of your own beside the repository. `PROCTOR_SHARED_DIR` belongs to one checkout and stays too. The script must still notice every change, or the scenarios judge old code. [Build only what changed](#build-only-what-changed) shows how.
- **Build separate parts side by side** in `prepare`, with `&` and a `wait` for each process id, so a build that fails still fails the script.
- **Keep an instance up** with `proctor env up` and run against it with `--reuse-instance` ([above](#keep-an-environment-up)), as long as only the specifications change. Such a run doesn't build the application again.

### Build only what changed

Let the build tool decide what changed, since it knows every input. A check of your own, such as comparing file times, misses a deleted file or a new version of a dependency, and the scenarios then judge old code.

Go skips linking when the program at its `-o` path is already the one it would build. So build to the place where the program stays:

```sh
mkdir -p "$PROCTOR_SHARED_DIR/bin"
go build -o "$PROCTOR_SHARED_DIR/bin/payments" ./cmd/payments
cp "$PROCTOR_SHARED_DIR/bin/payments" "$PROCTOR_RUN_DIR/payments"
```

These make it link again each time, though nothing changed:

- **`go build -o payments.part` and then `mv payments.part payments`:** Go looks for the program at the `-o` path and finds nothing there.
- **`-ldflags` with a value that is new each time,** such as the time of the build.
- **`-ldflags=-buildid=`:** the program no longer says what it was built from.

Have `up` start the copy in `$PROCTOR_RUN_DIR`, never the one in the shared folder. Another run of the checkout can build a newer program there while this run goes on, even before its `up` starts, and the scenarios then judge code the run wasn't started for.

## Processes on the host

A program `up` starts on the host, such as the application itself or a [simulator](../concepts.md#drivers-fakes-and-simulators), runs in the background, with standard input from `/dev/null` and its output in a log of the instance's folder; `up` records its process ID there for `down`:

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

`down` checks that the process ID still belongs to the program before it stops it, since the number can belong to another program by then, such as after the machine restarted. Under `proctor run`, a program started with `&` stays in the process group Proctor holds for the instance, and Proctor stops whatever of it `down` leaves, naming it in the report's `left_running`; after `proctor env up`, Proctor has let the group go, so `down` must stop it ([Keep an environment up](#keep-an-environment-up)). A program that starts children of its own needs a process group of its own for `down` to stop them all: start it with `setsid PROGRAM...` on Linux, or `perl -e 'setpgrp(0, 0); exec @ARGV' PROGRAM...` on macOS, which has no `setsid`, and stop the group with `kill -TERM -- "-$pid"`.

## Waiting until it answers

`up` returns only when what it started is ready, or the first scenario fails against a half-started application. `docker compose up --wait` waits until every service with a health check is healthy, so give every long-running service one that passes only once it serves: the [MongoDB](#mongodb) and [Cassandra](#cassandra) checks below show how a check can pass too early. For a program on the host, try until it answers, with a deadline:

```sh
deadline=$(($(date +%s) + 30))
until curl -fs --noproxy '*' -o /dev/null --max-time 2 "http://127.0.0.1:$(port 1)/healthz"; do
  if [ "$(date +%s)" -ge "$deadline" ]; then
    echo "payments didn't answer within 30 s; its log:" >&2
    tail -n 20 "$PROCTOR_INSTANCE_DIR/payments.log" >&2
    exit 1
  fi
  sleep 0.1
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
# in up, with q from A pair of scripts for your machine and CI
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
# ... and a later step that reads what the job wrote (EXE-07)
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

## A full or read-only disk

To check what the application does when a disk fills up (`ENOSPC`) or can't be written (`EROFS`), give it a small folder in memory or a read-only one:

- In [`proctor-sandbox`](../reference/drivers/programs.md#proctor-sandbox), `--tmpfs /data:64k` gives each command an empty 64 KiB folder at `/data`, and `--ro` a read-only one. Each command runs in a container of its own, so the program fills the folder itself in the same command, or in a process `cli.start` started.
- In a container the environment starts for the cli driver's [`container`](../reference/drivers/programs.md#commands-in-a-container) binding, mount a size-limited tmpfs, such as `--mount type=tmpfs,dst=/data,tmpfs-size=65536` (Compose: `tmpfs` with `size`).

Act commands run in that container too, so a scenario can fill the disk while the application runs, check what it does, and free it again:

```yaml
# proctor/proctor.yaml, in the cli driver's policy
commands:
  fill-data: { program: /bin/sh, args: [-c, "cat /dev/zero > /data/.fill 2>/dev/null; exit 0"], kind: act, targets: [data] }
  free-data: { program: /bin/rm, args: [-f, /data/.fill], kind: act, targets: [data] }
```

List `free-data` under the scenario's `cleanup` too, so a failed scenario leaves the disk empty for the next one.

A read-only mount (`--ro`, or `:ro` on a container's bind mount) is read-only from the start: remounting a folder read-only while the program runs needs privileges a proven container doesn't have. An I/O error (`EIO`) or a failed `fsync` is out of reach: making a filesystem fail on purpose needs a FUSE filesystem or the kernel's device mapper, which need privileges or a kernel extension Proctor's containers don't get. Check those paths at the application's own storage layer.

## A local AWS emulator

The dynamodb and sqs drivers, and an application under test, run against a local emulator, never real AWS. [Moto](https://github.com/getmoto/moto)'s server is maintained, Apache-2.0 licensed, needs no account or token to start, and serves DynamoDB, SQS, SES, KMS, S3, STS and most other services on one port, for amd64 and arm64; LocalStack requires an account's auth token to start since its 2026.03.0 release. Pin the image by digest, publish it on `127.0.0.1` only, and give it the account `000000000000`, which no real AWS account has:

```yaml
# proctor/environments/aws.compose.yaml
services:
  moto:
    image: motoserver/moto:5.2.7@sha256:9d6a02f85c40484818cece7a5f54cb27ca4a5eabcfe395c8da1462dcd4997219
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
- A table with row-level security needs a policy that shows the role every row, and a `SECURITY DEFINER` function a `REVOKE` ([PostgreSQL checks](../reference/drivers/databases.md#postgresql-checks)).
- The role logs in with a password, so `pg_hba.conf` must let it: the `postgres` image's default line, `host all all all scram-sha-256`, does. A server with a stricter file needs a line for it above any that rejects it, such as `hostssl app proctor_reader 0.0.0.0/0 scram-sha-256` (`host` without TLS), and `SELECT pg_reload_conf()`.

### MySQL and MariaDB

The [mysql driver](../reference/drivers/databases.md#mysql-checks) reads with a user that holds `SELECT` on the declared tables and nothing else; that page shows the statements. Run the client as `root` with its password in `MYSQL_PWD`, never in an argument: `MYSQL_PWD=$root_pw docker compose --project-name "$PROCTOR_INSTANCE_NAME" exec -T -e MYSQL_PWD db mysql -uroot`, and the `mariadb` image's client is `mariadb`.

- The user's host is `'%'`, since the driver connects from outside the database's container, through the Docker network's gateway, never as `localhost`.
- DB-04 also refuses an anonymous account, which a login could be taken for, what a grant to one gives every account, MySQL's `mandatory_roles` when it isn't empty, and on MariaDB 10.11 and later any grant to `PUBLIC`, which every account holds (`SHOW GRANTS FOR PUBLIC`).

### MongoDB

The [mongodb driver](../reference/drivers/databases.md#mongodb-checks) reads with a user that can only `find` in the declared collections; that page shows the role and the user, which `up` makes by giving mongosh in the container a script on standard input that first logs in as the root user, `db.getSiblingDB("admin").auth("root", "<password>")`, and gives `createUser` the made-up password as `pwd`. The URI's `authSource` is the user's database, such as `mongodb://proctor_reader:<password>@127.0.0.1:<port>/shop?authSource=shop`.

The `mongo` image's first start runs a temporary server on `127.0.0.1:27017` inside the container, to make the root user, then starts the final one with access control. Give the final server a port of its own, and use that port in the health check, in `ports` and, as `--port 27018`, in every `mongosh` run inside the container, which otherwise tries 27017:

```yaml
services:
  mongo:
    image: mongo:9.0
    command: ["mongod", "--port", "27018"]
    healthcheck:
      test: ["CMD", "mongosh", "--quiet", "--port", "27018", "--eval", "db.adminCommand('ping').ok"]
      interval: 1s
      retries: 120
```

With 27017 for both, two things go wrong. The image starts the final server without waiting for the temporary one's process to end, so on a loaded machine the port can still be taken: the container stops with exit code 48 and `Address already in use`. And a health check on `127.0.0.1` passes against the temporary server, before the root user exists, so `up --wait` returns while logging in still fails.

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

To see how the application starts another program, such as a command-line tool it bundles or an agent it runs, put `proctor-spy` in front of that program in the environment. It records each run's arguments, the names of its environment variables and whether a secret reached it, and a fake driver of mode `spy` reads the records. `up` copies the real program out of the image and makes the record file empty, and a Compose overlay for local runs mounts the spy in the program's place. In front of a long-running service, use it in local runs only; in a one-shot job it works in an authoritative run too. [Programs the application starts](../reference/drivers/fakes.md#programs-the-application-starts) has the scripts, the overlay, the job's service and the record's fields.
