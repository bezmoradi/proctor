# Parallel instances

A long suite spends most of its time waiting on the application. `proctor run` starts the environment itself with the [environment scripts](environments.md), and with `--instances N` it starts N copies ("instances") of it, splits the selected specification files among them, runs them at once, stops them, and writes one report with one verdict, as if it had been one run. Two runs on the same machine, from two people or agents, get different instances, so neither waits for the other.

Proctor knows an instance only by its number and name. What the number means, such as ports, container and database names or folders, is up to your scripts.

In short:

1. Make `up` safe to run several times at once: derive ports and names from the instance ([Give each instance its own state](#give-each-instance-its-own-state)).
2. Set `instances.max` and `parallel_safe: true` under `environment` ([Allow more than one instance](#allow-more-than-one-instance)).
3. Keep files that depend on each other in one `group`, and place a check of the environment itself on every instance ([Keep files together or place them on every instance](#keep-files-together-or-place-them-on-every-instance)).
4. `proctor run --instances 3` ([Run](#run)).

## Allow more than one instance

```yaml
# proctor/proctor.yaml
environment:
  up: env/up.sh
  down: env/down.sh
  instances: { max: 3 }
  parallel_safe: true
```

- `instances.max` caps `--instances`, from 1 to 32; without it the cap is 1.
- `parallel_safe: true` says each instance has its own state: without it `--instances` above 1 is refused (exit 3, ENV-02).

`prepare` runs once for all instances, and then the `up` scripts run at the same time, each with its own `PROCTOR_INSTANCE`, `PROCTOR_INSTANCE_NAME` and `PROCTOR_INSTANCE_DIR` and `PROCTOR_INSTANCES` set to how many the run starts ([What the scripts get](environments.md#what-the-scripts-get)). Each run locks the numbers it uses, lowest free first, so a second run started meanwhile gets the next free ones ([Logs, numbers and what is left running](environments.md#logs-numbers-and-what-is-left-running)).

## Give each instance its own state

An `up` script must be safe to run N times at once. Derive from `PROCTOR_INSTANCE` or `PROCTOR_INSTANCE_NAME` everything two instances could share: host ports, Compose project and container names, network subnets, database names, state folders. Build what they do share, such as image tags, in `prepare`, or tag what each `up` builds with the instance's name. Specifications and `proctor.yaml` name each instance's own things through `${instance.index}`, `${instance.name}` and `${instance.dir}` ([Instance names and folders](environments.md#instance-names-and-folders)).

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

A placed file's scenarios run once per instance: each run is in the report, and the summary counts the scenario once, as FAIL if any run failed, else ERROR, else NOT_RUN, else PASS. On more than one instance, each run of a placed scenario has its own `${run.id}`, which holds the instance's number ([The run id](../reference/specifications.md#the-run-id)), so two instances writing a value built from it never write the same one.

## Run

```sh
proctor run --instances 3
proctor run --instances 3 --timings last-report.json
proctor run --instances 3 --rerun-failed last-report.json
```

Proctor shares the selected files out by group, and a split file's scenarios and tables one by one, so the busiest instance has the least to do it can, weighing each scenario by how long it took last time, from the start of its first step to the end of the invariant check after it (the report's scenario `duration_ms`). Every run with `environment` keeps those durations, merged with the earlier ones, in its checkout's `timings.json` (see [Logs, numbers and what is left running](environments.md#logs-numbers-and-what-is-left-running)), and the next run of that checkout uses them, so a run needs no flag to be balanced. `--timings REPORT` uses a saved JSON report's durations instead, such as one a CI job kept; a report without scenario durations is refused (exit 3). A scenario is looked up by its file and id; one that moved to another file takes the duration of the one scenario with its id. A scenario with no duration weighs its steps (setup, steps and cleanup), the rows of a table sharing one row's, since a row is usually one request while a scenario waits for what it started; with some durations known, each step weighs their seconds per step. The first run of a checkout, and `--timings none`, weigh every scenario so. The same weights give the same plan. It prints the plan on stderr before anything starts: each instance's scenarios, weight and files, a split file as `commands (17 of 51 scenarios)`, counting its selected scenarios, the weight each placed file adds to every instance, the source of its weights and, when `parallel_safe` lets more than one instance run, the floor. The floor is the weight of the heaviest file, group, or split file's scenario or table, which one instance runs whole; the line gives it beside the weight of this run's busiest instance, and how many instances bring the busiest down to the floor by the weights alone (more can't finish sooner). When the heaviest is a file of several scenarios or tables, the line adds that `split: scenarios` on its manifest entry would let them run on different instances, if none relies on another having run before it. A run uses no more instances than there are files, groups and split files' scenarios and tables to share, and when that is fewer than `--instances` asks for, the plan's first line says so and why, such as `1 instance(s), not the 3 asked for: the selection holds 1 file(s) to share out, and a file runs whole on one instance, unless its manifest entry has split: scenarios`. With more than one instance, Proctor tags progress lines and results with `[instance <n>]`. `--only` and `--rerun-failed` select as usual, and a placed file runs only when the selection holds some of its scenarios.

Each instance has its own drivers, saved values, cookie jars, invariants and app-log window, and runs its own [fixtures](specifications.md#fixtures), and refreshes their credentials, for its own environment. The terminal's `Drivers:` list shows first, marked `(all instances)`, each driver that is the same program and version on every instance and has no proofs, then each instance's other drivers marked `(instance N)` (feature `run.instances_driver_list`). A `save.secret` value from any instance is scrubbed from every instance's output and from the report. Before it writes the report, Proctor checks that the instances ran every selected scenario once, and each placed scenario once per instance; anything else is an integrity violation (exit 4, ENV-05) naming the scenarios. Checks of the whole suite, such as that every [relation](../reference/specifications.md#state-checks-across-drivers) is used (INT-20), run once over the whole selection, not on each instance's share. An instance whose `up` fails, or whose binding or drivers can't be used, has its share NOT_RUN `instance_not_started` with the reason, while the others run; a failing `down` is an error too, since it may have left something behind. The exit code is the worst of all instances' (see [Exit codes](../reference/reports.md#exit-codes)). The report's fields are in [Instances](../reference/reports.md#instances).

An approved transcript replaces the instance's name with `${instance.name}` and its folder with `${instance.dir}`, so it compares the same on every instance; a value built from `${instance.index}` isn't replaced. A file placed on every instance must give the same received transcript or log on each, or the later one is ERROR `transcript_not_written`.

Authoritative mode checks one environment, which the trusted workflow starts, or which Proctor starts with the base commit's scripts under [`--base-environment`](ci-github.md#the-environment-from-the-base-commit); it never runs the tested commit's scripts, and `--authoritative --instances` is refused (exit 3, ENV-02). `proctor diff` lists `parallel_safe` turning on, a file leaving its group and a changed or removed `place` as weakenings, and a file joining a group or gaining a place with the other changes (see [`proctor diff`](../reference/diff.md)).
