# Parallel instances

A long suite spends most of its time waiting on the application. With `environment:` in `proctor.yaml`, `proctor run` starts the environment itself, and with `--instances N` it starts N copies ("instances") of it, splits the selected specification files among them, runs them at once, stops them, and writes one report with one verdict, as if it had been one run. Two runs on the same machine, from two people or agents, get different instances, so neither waits for the other.

Proctor knows an instance only by its number and name. What the number means, such as ports, container and database names or folders, is up to your scripts.

## Start the environment from Proctor

```yaml
# proctor/proctor.yaml
environment:
  prepare: env/prepare.sh
  up: env/up.sh
  down: env/down.sh
  binding: "${instance.dir}/binding.yaml"
  instances: { max: 3 }
  parallel_safe: true
```

- `up` and `down` are required, `prepare` is optional; each is a path under `proctor/`, protected and hashed like the rest of it (ENV-01). Proctor runs each as a program, not through a shell, so it must start with a `#!` line, such as `#!/bin/sh` or `#!/usr/bin/env bash`, and be executable: `chmod +x` it and commit the bit (Git mode 100755), or `git update-index --chmod=+x` it. `validate`, `integrity`, `run` and `mutate` refuse one that isn't (ENV-01), reading the mode from the working tree, or from the commit with `validate --commit`, `integrity` and `run --authoritative`. Keep a YAML file the scripts read, such as a Compose file, under `proctor/environments/`: any other YAML file under `proctor/` must be a specification the manifest lists (INT-05).
- `binding` is where `up` writes the instance's [binding](../reference/configuration.md), an absolute path that holds `${instance.dir}`, `${instance.index}` or `${instance.name}`; it defaults to `${instance.dir}/binding.yaml`.
- `name` is the start of every instance's name (`<name>-<number>`), such as a prefix your scripts already give Compose projects and containers: 1 to 40 lower-case letters, digits and single dashes, starting and ending with a letter or digit (ENV-01). Without it, Proctor makes it from `project`.
- `instances.max` caps `--instances`, from 1 to 32; without it the cap is 1.
- `parallel_safe: true` says each instance has its own state: without it `--instances` above 1 is refused (exit 3, ENV-02).

`proctor run` with no `--binding` then runs `prepare` once, `up` for each instance, the specifications, and `down` for each instance whose `up` was started, also when the run fails, errors or is interrupted. `proctor run --binding FILE` still checks an environment you started yourself, without the scripts, and `--env-file F` reads credentials from a file in the `PROCTOR_ENV_FILE` format, so the script that starts it needn't turn that file into shell variables; `--instances` and `--binding` don't go together.

Each script runs from the repository root, or with [`--base-environment`](ci-github.md#the-environment-from-the-base-commit) from a copy of the base commit's files, with its output in a log file, never on the terminal, and with these variables in place of any of the same name in Proctor's own environment:

| Variable | Value |
|---|---|
| `PROCTOR_INSTANCE` | the instance's number, from 1 |
| `PROCTOR_INSTANCES` | how many instances this run starts |
| `PROCTOR_INSTANCE_NAME` | `<name>-<number>`, where `<name>` is `environment.name`, or else `project` in lower case with every other character run as one `-`, at most 40 characters |
| `PROCTOR_INSTANCE_DIR` | the instance's own folder, mode 0700, emptied when the instance starts, for its binding, logs and state; the script may empty it itself, since Proctor keeps nothing in it |
| `PROCTOR_ENV_FILE` | an empty file, mode 0600, outside `PROCTOR_INSTANCE_DIR`, for `NAME=value` lines such as credentials, which Proctor looks up before the environment when it loads the binding, as `mutate` does; it is deleted after `down` |
| `PROCTOR_SHARED_DIR` | the checkout's shared folder, mode 0700, which stays from run to run, for what every instance and every later run can reuse, such as a download cache (below) |
| `PROCTOR_CHECKOUT` | the checkout under test, the repository root: the folder the script runs in, except with `--base-environment`, whose scripts run in the base commit's copy and reach the tested files only through this variable (feature `environment.checkout`) |

`prepare` gets only `PROCTOR_INSTANCES`, `PROCTOR_SHARED_DIR` and `PROCTOR_CHECKOUT` of these, runs under a lock so two runs of the project never prepare at once, and logs to its checkout's `prepare.log` (below): build shared images or fill a download cache there, so the `up` scripts, which run at the same time, don't race on them. `PROCTOR_SHARED_DIR` is `shared/` in the checkout's folder (below), so two checkouts never share it, and Proctor makes it and never empties it, so it survives runs: keep there what makes the next run faster, with a stamp of what it was made from, such as the SHA-256 of a lock file, so `prepare` can skip work that is already done (feature `environment.shared_dir`). Let `prepare` write it and `up` and `down` only read it, and write a file whole and rename it into place, since a second run of the checkout can prepare while the first one's instances read it. Delete the folder whenever no run of the checkout is going, to start afresh; the next `prepare` fills it again, and the system may clear `$TMPDIR` too. `up` and `down` log to `up.log` and `down.log` in `$TMPDIR/proctor-instances/<name>/<number>/`, which also holds the instance's folder, `state/`, and stays after the run until the instance's number is used again. Proctor marks the number's folder before `up` and clears the mark after a `down` that succeeds. When a run takes a number whose mark is still there, because the run before was killed, the machine stopped, or its `down` failed, Proctor first runs `down` with the old folder and the same variables, so `down` still finds what `up` recorded there, such as process ids, and only then empties the folder; that `down` logs to `recover.log`, and the run's `Instance:` line says it ran. A `mutate` run also runs `down` first on a marked number, and marks the number itself only when it runs [the environment's scripts](mutation-testing.md#use-the-environments-scripts). `--up-timeout` (default 45m, for `prepare` too) and `--down-timeout` (10m) bound them; a script that overruns has its process group stopped. `up` and `down` run in one process group that Proctor holds open for the instance's whole run, so its number can't be given to anyone else's processes. After `down`, Proctor stops whatever is still in it, such as a server `up` started with `&` that `down` didn't stop (SIGTERM, then SIGKILL after 5 seconds), and the `Instance:` line and the report's `left_running` name each one. A process started with `setsid`, a daemon that leaves its session, and containers, which the container engine runs, aren't in the group: `down` must stop those itself.

Instance folders live under `$TMPDIR/proctor-instances/<name>/`. Each run locks the numbers it uses there for as long as it runs, lowest free first: a lone run gets 1 to N, and a second run started meanwhile gets the next free numbers. A number [kept up](#keep-an-environment-up) isn't free. The numbers, and the `prepare` lock, belong to the project on the whole machine, so two checkouts of one repository, such as Git worktrees, never get the same number, whose ports and names their scripts would share. What belongs to one checkout, `timings.json`, `prepare.log` and the shared folder `shared/`, lives in `$TMPDIR/proctor-instances/<name>/checkouts/<checkout>/`, where `<checkout>` is the first 16 hexadecimal digits of the SHA-256 of the repository root's real path, so each checkout plans with its own durations; the plan's `weights:` line names the file it read. `proctor mutate` takes one number the same way, and passes `PROCTOR_INSTANCE`, `PROCTOR_INSTANCES` and `PROCTOR_INSTANCE_NAME` to its own scripts. Scripts, slots and `--instances` need a Unix system.

When `prepare`, `up` or `down` fails, the terminal says so once for `prepare`, which runs once for all instances (`ERROR prepare: no instance started, because …`), and per instance for `up` and `down`, each with the path of its log and its last 20 lines, each cut at 240 bytes. Before it shows them, Proctor replaces with `[redacted]` the credentials and secrets the run knows, the value of each of its own environment variables with a [sensitive name](../security-model.md#what-proctor-enforces), and, for `up` and `down`, every value in `PROCTOR_ENV_FILE`. The report has the same lines in the script's `log_tail` (see [Instances in the report](../reference/reports.md#instances)).

## Give each instance its own state

An `up` script must be safe to run N times at once. Derive from `PROCTOR_INSTANCE` or `PROCTOR_INSTANCE_NAME` everything two instances could share: host ports, Compose project and container names, network subnets, database names, state folders. Build what they do share, such as image tags, in `prepare`.

Specifications and `proctor.yaml` use the same name through these references, which Proctor fills in itself; no binding can set them:

| Reference | Value | Where it works |
|---|---|---|
| `${instance.index}` | the instance's number, as in `PROCTOR_INSTANCE` | steps' `with`, expectations, invariants, driver policies, `environment.binding` and `mutation.binding` |
| `${instance.name}` | the instance's name, as in `PROCTOR_INSTANCE_NAME` | the same places |
| `${instance.dir}` | the instance's own folder, as in `PROCTOR_INSTANCE_DIR` | steps' `with`, expectations, invariants, a cli command's `program` and `dir` (at their start), `args` and `fixed_env`, `environment.binding` and `mutation.binding` (feature `instance.dir`); any other driver policy that holds it is refused (exit 3, ENV-01) |

A cli command runs a program in the instance's folder, runs in it, or gets a path in it, through `${instance.dir}` in its policy, `program: ${instance.dir}/bin/app`, `dir: ${instance.dir}/work` or `fixed_env: { HOME: "${instance.dir}/home" }`, and a step names a file there as `${instance.dir}/work/out.txt` (see [CLI checks](../reference/drivers/programs.md#cli-checks)); the report shows the path as it is. Every scenario the instance runs shares the folder, so a scenario that writes there names what it writes with `${run.id}`, as `${instance.dir}/${run.id}`, so no other scenario can leave what it reads. An fs root gets the folder through the binding `up` writes, `drivers: { files: { roots: { work: <the folder> } } }` ([File checks](../reference/drivers/programs.md#file-checks)). A path that `up` gives a cli command goes into the binding as plain text, `drivers: { cli: { values: { WORK_DIR: <the folder> } } }`, or into the command's `fixed_env` as `${instance.dir}`, both of which work under [`--base-environment`](ci-github.md#the-environment-from-the-base-commit) too. Only a secret goes into `PROCTOR_ENV_FILE`, as `NAME=value`, with the binding naming it as `NAME_env: NAME`: Proctor treats every value it reads that way as a secret and hides it as `[redacted]` wherever it appears in the run's output, so a folder given that way also hides every other path that starts with it, such as a `wrapper` in that folder, which `proof wrapper` then shows as `[redacted]/bin/wrapper`.

With `--binding`, or in authoritative mode, `${instance.index}` and `${instance.name}` are instance 1's values, so a stack you start yourself for those runs must be named as instance 1 (`<name>-1`), the same as `up` names it under `PROCTOR_INSTANCE=1`: a stack under another name makes a scope built from `${instance.name}` match nothing, and every absence check pass without looking. `${instance.dir}` is then an empty folder, mode 0700, that Proctor makes in `$TMPDIR` for the run, only when the configuration or a selected specification uses it, and deletes when the run ends. No `up` ran to put anything there, so a suite that reads what `up` left in the instance's folder can't run this way: give such a path in the binding instead, as `values` or a root. `proctor mutate` fills all three in for the instance number it takes.

The docker driver reads one daemon that every instance shares, so its `scope` must follow the instance, or each instance would read the others' objects, or none of its own, and an absence check would pass without looking. With `parallel_safe: true`, every scope value must hold `${instance.name}` or `${instance.index}` (exit 3, ENV-03):

```yaml
drivers:
  docker:
    official: docker
    policy:
      scope:
        - { label: com.docker.compose.project, value: "${instance.name}" }
```

Build container names from the same value (`${instance.name}-worker-${n}`). A step's or invariant's own `labels` filter on a label every scope entry filters, with a value that matches no scope value on instance 1 or 2, such as `{ com.docker.compose.project: myapp }` beside the scope above, can never match anything, so it is refused too (exit 3, ENV-03), with or without `parallel_safe`. A specification that still spells a fixed name reads "not found" on every instance; to make such a gap fail loudly, check that your own objects are there in a file placed first on every instance.

## Keep files together or place them on every instance

```yaml
# proctor/manifest.yaml
specifications:
  - { id: stack, path: specs/stack.yaml, place: every_instance_first }
  - { id: gate, path: specs/gate.yaml, group: gate }
  - { id: gate-work, path: specs/gate-work.yaml, group: gate }
  - { id: sessions, path: specs/sessions.yaml }
  - { id: commands, path: specs/commands.yaml, split: scenarios }
  - { id: diagnostics, path: specs/diagnostics.yaml, place: every_instance_last }
```

- Files of one `group` run on the same instance, in manifest order; a file with no group is a group of its own. A group's files must be listed one after another (ENV-04).
- `place: every_instance_first` runs a file on every instance before its share, such as a check of the environment itself, and `every_instance_last` after it, such as a check of what everything before it left. They must be listed first and last in the manifest, so one instance runs files in manifest order, and can't be in a group (ENV-04).
- `split: scenarios` shares a file's scenarios out one by one, for a file of many scenarios that don't depend on each other, such as checks of one command's options (feature `manifest.split`). A table runs whole on one instance, with every table that shares its setup through `setup_from`, since its rows share that setup, its teardown and its `${run.id}`, and a row may read what an earlier row left. Each scenario has its own `${run.id}`, saved values, handles and cookie jars, but Proctor can't tell whether one relies on another having run before it on the same environment, such as through a fixed target, a fixed path in `${instance.dir}` or the application's state: `split` is a promise that review of the manifest makes. One instance runs a split file's scenarios in the file's order, and the results and the report keep the file's order, each scenario tagged with the instance that ran it; the file is listed under each instance that ran some of it (`instances.runs[].specifications`). A placed or grouped file can't be split (ENV-04), and `proctor diff` lists a file gaining `split` as a weakening (`split_enabled`).

A placed file's scenarios run once per instance: each run is in the report, and the summary counts the scenario once, as FAIL if any run failed, else ERROR, else NOT_RUN, else PASS. On more than one instance, each run of a placed scenario has its own `${run.id}`, which holds the instance's number (its form is in [Concepts](../concepts.md#scenarios-and-steps)), so two instances writing a value built from it never write the same one.

## Run

```sh
proctor run --instances 3
proctor run --instances 3 --timings last-report.json
proctor run --instances 3 --rerun-failed last-report.json
```

Proctor shares the selected files out by group, and a split file's scenarios and tables one by one, so the busiest instance has the least to do it can, weighing each scenario by how long it took last time, from the start of its first step to the end of the invariant check after it (the report's scenario `duration_ms`). Every run with `environment` keeps those durations, merged with the earlier ones, in its checkout's `timings.json` (see [Start the environment from Proctor](#start-the-environment-from-proctor)), and the next run of that checkout uses them, so a run needs no flag to be balanced. `--timings REPORT` uses a saved JSON report's durations instead, such as one a CI job kept; a report without scenario durations, as older versions wrote, is refused (exit 3). A scenario is looked up by its file and id; one that moved to another file takes the duration of the one scenario with its id. A scenario with no duration weighs its steps (setup, steps and cleanup), the rows of a table sharing one row's, since a row is usually one request while a scenario waits for what it started; with some durations known, each step weighs their seconds per step. The first run of a checkout, and `--timings none`, weigh every scenario so. The same weights give the same plan. It prints the plan on stderr before anything starts: each instance's scenarios, weight and files, a split file as `commands (17 of 51 scenarios)`, counting its selected scenarios, the weight each placed file adds to every instance, the source of its weights and, when `parallel_safe` lets more than one instance run, the floor. The floor is the weight of the heaviest file, group, or split file's scenario or table, which one instance runs whole; the line gives it beside the weight of this run's busiest instance, and how many instances bring the busiest down to the floor by the weights alone (more can't finish sooner). When the heaviest is a file of several scenarios or tables, the line adds that `split: scenarios` on its manifest entry would let them run on different instances, if none relies on another having run before it. A run uses no more instances than there are files, groups and split files' scenarios and tables to share, and when that is fewer than `--instances` asks for, the plan's first line says so and why, such as `1 instance(s), not the 3 asked for: the selection holds 1 file(s) to share out, and a file runs whole on one instance, unless its manifest entry has split: scenarios`. With more than one instance, Proctor tags progress lines and results with `[instance <n>]`. `--only` and `--rerun-failed` select as usual, and a placed file runs only when the selection holds some of its scenarios.

Each instance has its own drivers, saved values, cookie jars, invariants and app-log window, and runs its own [fixtures](specifications.md#fixtures), and refreshes their credentials, for its own environment. The terminal's `Drivers:` list shows first, marked `(all instances)`, each driver that is the same program and version on every instance and has no proofs, then each instance's other drivers marked `(instance N)` (feature `run.instances_driver_list`). A `save.secret` value from any instance is scrubbed from every instance's output and from the report. Before it writes the report, Proctor checks that the instances ran every selected scenario once, and each placed scenario once per instance; anything else is an integrity violation (exit 4, ENV-05) naming the scenarios. Checks of the whole suite, such as that every [relation](../reference/specifications.md#state-checks-across-drivers) is used (INT-20), run once over the whole selection, not on each instance's share. An instance whose `up` fails, or whose binding or drivers can't be used, has its share NOT_RUN `instance_not_started` with the reason, while the others run; a failing `down` is an error too, since it may have left something behind. The exit code is the worst of all instances' (see [Exit codes](../reference/reports.md#exit-codes)). The report's fields are in [Instances](../reference/reports.md#instances).

An approved transcript replaces the instance's name with `${instance.name}` and its folder with `${instance.dir}`, so it compares the same on every instance; a value built from `${instance.index}` isn't replaced. A file placed on every instance must give the same received transcript or log on each, or the later one is ERROR `transcript_not_written`.

Authoritative mode checks one environment, which the trusted workflow starts, or which Proctor starts with the base commit's scripts under [`--base-environment`](ci-github.md#the-environment-from-the-base-commit); it never runs the tested commit's scripts, and `--authoritative --instances` is refused (exit 3, ENV-02). `proctor diff` lists `parallel_safe` turning on, a file leaving its group and a changed or removed `place` as weakenings, and a file joining a group or gaining a place with the other changes (see [`proctor diff`](../reference/diff.md)).

## Keep an environment up

While you write specifications or scripts, start an instance once and run against it as often as needed:

```sh
proctor env up              # prepare, then up for the lowest free number, left up
proctor validate --instance 1  # validate with instance 1's binding and values, as run does before it sends anything
proctor run --instance 1    # the scenarios against instance 1, without prepare, up or down
proctor env status          # the project's instances that are up
proctor env down            # down for each instance this checkout keeps up
```

- `proctor env up` runs the scripts as `proctor run` does: the same numbers, folders, variables, logs, process group, limits (`--up-timeout`, `--down-timeout`) and `down` first on a number whose last run never ran its own. `--instance N` asks for number N, from 1 to 64. When `up` succeeds and its `PROCTOR_ENV_FILE` and binding can be read, it records the instance as kept up (`kept.json` in the number's folder), prints its folder, which holds its logs, and the commands to validate and run against it and stop it, and exits 0. Otherwise it runs `down` and exits as a run would: 2 when a script fails, the case where a run's scenarios are NOT_RUN `instance_not_started`, and 3 when the binding can't be read. A number already kept up is refused (exit 3, ENV-06), and one a run holds exits 2.
- `proctor run --instance N` runs the selected specifications against kept-up instance N, with its binding, its `PROCTOR_ENV_FILE` and its `${instance.index}`, `${instance.name}` and `${instance.dir}`, and locks its number while it runs; the instance stays up. A number that isn't kept up is refused (exit 3, ENV-06), and one another run holds exits 2. It doesn't go with `--instances`, `--binding`, `--authoritative`, `--up-timeout` or `--down-timeout` (exit 3, ENV-06). `run` and `validate` refuse a `--binding` that an instance's `up` wrote, one inside `$TMPDIR/proctor-instances/<name>/<number>/` or at `environment.binding` for any number (exit 3, ENV-06), since with `--binding` `${instance.*}` are instance 1's values and a new empty folder, so a check scoped by them could look at another instance's stack, or at nothing, and pass without looking.
- `proctor validate --instance N` checks the binding and what depends on the machine as `validate --binding` does, with kept-up instance N's binding, its `PROCTOR_ENV_FILE` and its `${instance.*}` values, without contacting the application; it doesn't lock the number. A number that isn't kept up, or a configuration without `environment`, is refused (exit 3, ENV-06), and it doesn't go with `--commit`, `--binding` or `--env-file` (exit 3, ENV-06).
- A kept number stays taken: `run`, `mutate` and `env up` skip it, and a run that can't get enough numbers says how many are kept.
- `proctor env down` runs `down` for each instance this checkout keeps up, or with `--instance N` for that one, kept up or left up by a run that never ran its `down`, from any checkout of the project. It then stops what is left in that `down`'s process group, clears the mark and deletes `PROCTOR_ENV_FILE`. With nothing kept up it says so and exits 0; a `down` that fails exits 2 and leaves the number marked, so the next run on it runs `down` first.
- `proctor env status` lists the project's instances that are kept up (since when, from which checkout, and the command to run against it), left up by a run that never ran `down`, or held by a run now.
- Proctor holds an instance's process group only while a command runs. A process `up` started with `&` that still runs when `env up` ends keeps running, and the `Instance:` line names it; `down` must stop it, since Proctor can't once it has let the group go. [Processes on the host](environments.md#processes-on-the-host) shows how.
