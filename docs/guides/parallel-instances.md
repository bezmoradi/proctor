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

- `up` and `down` are required, `prepare` is optional; each is a path under `proctor/`, protected and hashed like the rest of it (ENV-01). Keep a YAML file the scripts read, such as a Compose file, under `proctor/environments/`: any other YAML file under `proctor/` must be a specification the manifest lists (INT-05).
- `binding` is where `up` writes the instance's [binding](../reference/configuration.md), an absolute path that holds `${instance.dir}`, `${instance.index}` or `${instance.name}`; it defaults to `${instance.dir}/binding.yaml`.
- `name` is the start of every instance's name (`<name>-<number>`), such as a prefix your scripts already give Compose projects and containers: 1 to 40 lower-case letters, digits and single dashes, starting and ending with a letter or digit (ENV-01). Without it, Proctor makes it from `project`.
- `instances.max` caps `--instances`, from 1 to 32; without it the cap is 1.
- `parallel_safe: true` says each instance has its own state: without it `--instances` above 1 is refused (exit 3, ENV-02).

`proctor run` with no `--binding` then runs `prepare` once, `up` for each instance, the specifications, and `down` for each instance whose `up` was started, also when the run fails, errors or is interrupted. `proctor run --binding FILE` still checks an environment you started yourself, without the scripts, and `--env-file F` reads credentials from a file in the `PROCTOR_ENV_FILE` format, so the script that starts it needn't turn that file into shell variables; `--instances` and `--binding` don't go together.

Each script runs from the repository root with its output in a log file, never on the terminal, and with these variables in place of any of the same name in Proctor's own environment:

| Variable | Value |
|---|---|
| `PROCTOR_INSTANCE` | the instance's number, from 1 |
| `PROCTOR_INSTANCES` | how many instances this run starts |
| `PROCTOR_INSTANCE_NAME` | `<name>-<number>`, where `<name>` is `environment.name`, or else `project` in lower case with every other character run as one `-`, at most 40 characters |
| `PROCTOR_INSTANCE_DIR` | the instance's own folder, mode 0700, emptied when the instance starts, for its binding, logs and state; the script may empty it itself, since Proctor keeps nothing in it |
| `PROCTOR_ENV_FILE` | an empty file, mode 0600, outside `PROCTOR_INSTANCE_DIR`, for `NAME=value` lines such as credentials, which Proctor looks up before the environment when it loads the binding, as `mutate` does; it is deleted after `down` |

`prepare` gets only `PROCTOR_INSTANCES` of these, runs under a lock so two runs never prepare at once, and logs to `prepare.log` beside the instance folders: build shared images or fill a download cache there, so the `up` scripts, which run at the same time, don't race on them. `up` and `down` log to `up.log` and `down.log` in `$TMPDIR/proctor-instances/<name>/<number>/`, which also holds the instance's folder, `state/`, and stays after the run until the instance's number is used again. Proctor marks the number's folder before `up` and clears the mark after a `down` that succeeds. When a run takes a number whose mark is still there, because the run before was killed, the machine stopped, or its `down` failed, Proctor first runs `down` with the old folder and the same variables, so `down` still finds what `up` recorded there, such as process ids, and only then empties the folder; that `down` logs to `recover.log`, and the run's `Instance:` line says it ran. A `mutate` run doesn't do this. `--up-timeout` (default 45m, for `prepare` too) and `--down-timeout` (10m) bound them; a script that overruns has its process group stopped. `up` and `down` run in one process group that Proctor holds open for the instance's whole run, so its number can't be given to anyone else's processes. After `down`, Proctor stops whatever is still in it, such as a server `up` started with `&` that `down` didn't stop (SIGTERM, then SIGKILL after 5 seconds), and the `Instance:` line and the report's `left_running` name each one. A process started with `setsid`, a daemon that leaves its session, and containers, which the container engine runs, aren't in the group: `down` must stop those itself.

Instance folders live under `$TMPDIR/proctor-instances/<name>/`. Each run locks the numbers it uses there for as long as it runs, lowest free first: a lone run gets 1 to N, and a second run started meanwhile gets the next free numbers. `proctor mutate` takes one number the same way, and passes `PROCTOR_INSTANCE`, `PROCTOR_INSTANCES` and `PROCTOR_INSTANCE_NAME` to its own scripts. Scripts, slots and `--instances` need a Unix system.

## Give each instance its own state

An `up` script must be safe to run N times at once. Derive from `PROCTOR_INSTANCE` or `PROCTOR_INSTANCE_NAME` everything two instances could share: host ports, Compose project and container names, network subnets, database names, state folders. Build what they do share, such as image tags, in `prepare`.

Specifications and `proctor.yaml` use the same name through `${instance.name}` and `${instance.index}`, which Proctor fills in itself; no binding can set them. They work in steps, expectations, invariants, driver policies and `mutation.binding`. With `--binding`, or in authoritative mode, they are instance 1's values, so a stack you start yourself for those runs must be named as instance 1 (`<name>-1`), the same as `up` names it under `PROCTOR_INSTANCE=1`: a stack under another name makes a scope built from `${instance.name}` match nothing, and every absence check pass without looking. `proctor mutate` fills them in with the number it takes.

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
  - { id: diagnostics, path: specs/diagnostics.yaml, place: every_instance_last }
```

- Files of one `group` run on the same instance, in manifest order; a file with no group is a group of its own. A group's files must be listed one after another (ENV-04).
- `place: every_instance_first` runs a file on every instance before its share, such as a check of the environment itself, and `every_instance_last` after it, such as a check of what everything before it left. They must be listed first and last in the manifest, so one instance runs files in manifest order, and can't be in a group (ENV-04).

A placed file's scenarios run once per instance: each run is in the report, and the summary counts the scenario once, as FAIL if any run failed, else ERROR, else NOT_RUN, else PASS.

## Run

```sh
proctor run --instances 3
proctor run --instances 3 --timings last-report.json
proctor run --instances 3 --rerun-failed last-report.json
```

Proctor shares the selected files out by group so the busiest instance has the least to do it can, weighing each scenario by how long it took last time, from the start of its first step to the end of the invariant check after it (the report's scenario `duration_ms`). Every run with `environment` keeps those durations, merged with the earlier ones, in `$TMPDIR/proctor-instances/<name>/timings.json`, and the next run on that machine uses them, so a run needs no flag to be balanced. `--timings REPORT` uses a saved JSON report's durations instead, such as one a CI job kept; a report without scenario durations, as older versions wrote, is refused (exit 3). A scenario is looked up by its file and id; one that moved to another file takes the duration of the one scenario with its id. A scenario with no duration weighs its steps (setup, steps and cleanup), the rows of a table sharing one row's, since a row is usually one request while a scenario waits for what it started; with some durations known, each step weighs their seconds per step. The first run on a machine, and `--timings none`, weigh every scenario so. The same weights give the same plan. It prints the plan on stderr before anything starts, with the source of its weights and, when `parallel_safe` lets more than one instance run, the floor: the heaviest file or group, which one instance runs alone, and how many instances reach it by the weights alone (more can't finish sooner, since a file never splits; a run can only go below it by splitting that file's scenarios into files that don't depend on each other), uses no more instances than there are groups to share, and with more than one instance, tags progress lines and results with `[instance <n>]`. `--only` and `--rerun-failed` select as usual, and a placed file runs only when the selection holds some of its scenarios.

Each instance has its own drivers, saved values, cookie jars, invariants and app-log window. A `save.secret` value from any instance is scrubbed from every instance's output and from the report. Before it writes the report, Proctor checks that the instances ran every selected scenario once, and each placed scenario once per instance; anything else is an integrity violation (exit 4, ENV-05) naming the scenarios. Checks of the whole suite, such as that every [relation](../reference/specifications.md#state-checks-across-drivers) is used (INT-20), run once over the whole selection, not on each instance's share. An instance whose `up` fails, or whose binding or drivers can't be used, has its share NOT_RUN `instance_not_started` with the reason, while the others run; a failing `down` is an error too, since it may have left something behind. The exit code is the worst of all instances' (see [Exit codes](../reference/reports.md#exit-codes)). The report's fields are in [Reports](../reference/reports.md#reports).

An approved transcript replaces the instance's name with `${instance.name}`, so it compares the same on every instance; a value built from `${instance.index}` isn't replaced. A file placed on every instance must give the same received transcript or log on each, or the later one is ERROR `transcript_not_written`.

Authoritative mode checks one environment that the trusted workflow starts, and never runs the tested commit's scripts: `--authoritative --instances` is refused (exit 3, ENV-02). `proctor diff` lists `parallel_safe` turning on, a file leaving its group and a changed or removed `place` as weakenings, and a file joining a group or gaining a place with the other changes (see [`proctor diff`](../reference/diff.md)).
