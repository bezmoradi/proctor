# Parallel instances

A long suite spends most of its time waiting on the application. `proctor run` starts the environment itself with the [environment scripts](environments.md). Once the project allows more than one, it starts several copies ("instances") of it, as many as it [chooses](#how-many-instances) or `--instances N` asks for, puts the selected specification files in one queue, from which each instance takes the next file when it finishes one, stops them, and writes one report with one verdict, as if it had been one run. Two runs on the same machine, from two people or agents, get different instances, and run side by side as long as there are [numbers for both](#when-no-number-is-free).

Proctor knows an instance only by its number and name. What the number means, such as ports, container and database names or folders, is up to your scripts.

In short:

1. Make `up` safe to run several times at once: derive ports and names from the instance ([Give each instance its own state](#give-each-instance-its-own-state)).
2. Set `instances.max` above 1 under `environment` ([Allow more than one instance](#allow-more-than-one-instance)).
3. Keep files that depend on each other in one `group`, and place a check of the environment itself on every instance ([Keep files together or place them on every instance](#keep-files-together-or-place-them-on-every-instance)).
4. `proctor run`, which chooses how many to start, or `proctor run --instances 3` ([Run](#run)).

## Allow more than one instance

```yaml
# proctor/proctor.yaml
environment:
  up: env/up.sh
  down: env/down.sh
  instances: { max: 3 }
```

- `instances.max`, from 1 to 32, is the most instances of the project up at once on the machine, among runs with the same `TMPDIR`: a run's own, those other runs hold and those [`proctor env up`](environments.md#keep-an-environment-up) keeps up, together, so the instance numbers are always 1 to `instances.max`, the range the scripts derive ports and names from. Without it the cap is 1. `--instances` above the cap is refused (exit 3, ENV-02). A command that needs more numbers than are free up to the cap [waits or is refused](#when-no-number-is-free). Above 1 it says each instance has its own state, so raise it only once each `up` gives its instance its own ([Give each instance its own state](#give-each-instance-its-own-state)).

`prepare` runs once for all instances, and then the `up` scripts run at the same time, each with its own `PROCTOR_INSTANCE`, `PROCTOR_INSTANCE_NAME` and `PROCTOR_INSTANCE_DIR` and `PROCTOR_INSTANCES` set to how many the run starts ([What the scripts get](environments.md#what-the-scripts-get)). Each run locks the numbers it uses, lowest free first up to `instances.max`, so a second run started meanwhile gets the next free ones, or [waits or is refused](#when-no-number-is-free) when too few are left ([Logs, numbers and what is left running](environments.md#logs-numbers-and-what-is-left-running)).

## How many instances

Without `--instances`, `proctor run` chooses the number itself, locally, in a rehearsal and in an authoritative run. It takes the lowest of:

- `instances.max`, in an authoritative run the base commit's; 1 when it isn't set, since the project hasn't said that each instance has its own state
- the entries of the queue, since an instance without one would do nothing ([Run](#run))
- one for every two cores Proctor may use, which in a Linux container are the cores the container is limited to; at least 1
- what fits in the available memory, counting 1 GB for each instance and leaving 1 GB free, in a Linux container within the container's own limit; at least 1, and 1 where Proctor can't tell how much is available. On macOS, available is what Activity Monitor doesn't count as used: free memory and cached files
- the instance numbers that are free

When there was something to choose, it says the number, what decided it and how to get the same number again, on stderr before anything starts:

```text
proctor run: 3 instances, the most proctor/proctor.yaml allows (environment.instances.max); --instances 3 starts as many again
proctor run: 2 instances, since 3.4 GB of memory is available, and Proctor counts 1 GB for each instance and leaves 1 GB free; --instances 2 starts as many again
```

The report has the number as the length of `instances.runs`, also with `--brief`, which doesn't print the line. The number never changes what a scenario is judged by, only how long the run takes.

A local run looks again every 5 seconds while work waits in its queue, and starts one more instance when there is room (feature `run.grows`): a number up to `instances.max` is free, one more fits in the cores and the available memory as above, the computer's load is below the number of cores Proctor may use, and the work that is left takes at least 10 seconds and three times as long as an instance took to start. It says so, `proctor run: instance 2 starts too, since there is room for it: 5 of 31 scenarios done, after 5s`, and the report has `added_after_ms` on that instance. Know this about an instance added later:

- Its `up` gets in `PROCTOR_INSTANCES` how many instances the run has started, this one included, and `prepare` doesn't run again: it got the number of instances the run began with. So don't let `prepare` make something for each instance; do that in `up`.
- It runs the files placed on every instance too.
- When it doesn't start or never gets ready, the run says why on stderr and in the report, goes on with the instances it has, and its result doesn't change. A `down` that fails is an error of the run, as for any instance (exit 2).
- When the queue is empty before it is ready, its `up` is ended and its `down` runs.

The run adds none once a file of the working tree changed after its first `up` began, and says so: an `up` that builds the application would build other code than the first instance tests. It compares the files `git status` looks at, by size and time, so it doesn't see a change to an ignored file, and one that `up` itself writes counts too.

An authoritative run and a rehearsal keep the number they began with, and so does a run with `--instances` or `--reuse-instance`.

`--instances N` always wins. Give it when:

- **the suite mostly waits**, for the application or for time to pass: it gains from more instances than Proctor chooses, also from more than there are cores. Proctor can't tell that beforehand. An instance keeps a driver, the application and Proctor itself busy, so a suite that hardly waits gets slower, not faster, with an instance for each core, and its steps could miss their time limits.
- **`up` takes longer than the scenarios**: one instance can end sooner, since Proctor doesn't know how long `up` takes.
- **one instance of the application needs much more than 1 GB, or much less**: Proctor doesn't know how much it needs.
- **`prepare` makes something for each instance**: an instance added later wouldn't have it.
- **another run of the project shall go on beside it**: a run that chooses can take every free number, and the other one then [waits or is refused](#when-no-number-is-free).
- **you repeat what one instance ran**: `--instances 1` ([Repeat what one instance ran](#repeat-what-one-instance-ran)).

`--reuse-instance` always runs on the one instance it names. Each copy `proctor mutate` or `proctor discover` makes runs on one instance.

When a run without `instances.max` passes, could have shared its files or split scenarios among instances, and its scenarios took 20 seconds or more, it says at the end that the project can allow more, and what must be true first. It doesn't with `--instances` or `--brief`, or when `instances.max` is set, also to 1.

### When no number is free

Other runs of the project and kept-up instances can hold so many numbers that too few are left. Then:

- A `proctor run` without `--instances`, also a rehearsal or an authoritative one, `proctor mutate` and `proctor discover` wait until other runs end and enough numbers are free, and say so once on stderr, and again when the wait is over, with how long it took (feature `run.wait_over`). They get them in the order they came, so a run that needs two free numbers isn't passed by later ones that need one (feature `run.turns`). Only `proctor run --instances N` and `proctor env up` take no turn: they never wait, so they can take a free number that a waiting run hoped for. A run chooses how many it takes again when its turn comes. Free numbers go to waiting runs first, then to the running ones that [want one more](#how-many-instances), one each, in the order they asked; while one of those asks, a run that starts takes only the number it needs. [An interrupt](../reference/cli.md#how-an-interrupt-ends-a-command) ends the wait at once (exit 2).
- They are refused (exit 3, ENV-02) when kept-up instances hold so many numbers that waiting can't help, since those don't end by themselves, also when the last run ends and leaves only them.
- `proctor run --instances N` is refused at once (exit 3, ENV-02): it asks for that many now. So is `proctor env up`, since the instance it starts takes its number from every later run until someone stops it, which shouldn't happen unseen after a long wait.

```text
proctor run: waiting: this run needs 1 free instance number, and none of 1 to 4 is free: instances 1, 2, 3 and 4 are held by another run of this project on this machine until it ends
proctor run: the wait is over, after 41.2s
```

Both messages name what holds the numbers. `proctor env down --instance N` stops a kept-up instance, and `proctor run --reuse-instance N` runs against it instead. A scenario must not start a run of its own project with the same `TMPDIR`: it could wait for the run it is part of.

## Give each instance its own state

An `up` script must be safe to run N times at once. Derive from `PROCTOR_INSTANCE` or `PROCTOR_INSTANCE_NAME` everything two instances could share: host ports, Compose project and container names, network subnets, database names, state folders. Build what they do share, such as image tags, in `prepare`, or tag what each `up` builds with the instance's name. Specifications and `proctor.yaml` name each instance's own things through `${instance.index}`, `${instance.name}` and `${instance.dir}` ([Instance names and folders](environments.md#instance-names-and-folders)).

The docker driver reads one daemon that every instance shares, so its `scope` must follow the instance, or each instance would read the others' objects, or none of its own, and an absence check would pass without looking. With `instances.max` above 1, every scope value must hold `${instance.name}` or `${instance.index}` (exit 3, ENV-03):

```yaml
drivers:
  docker:
    official: docker
    policy:
      scope:
        - { label: com.docker.compose.project, value: "${instance.name}" }
```

Build container names from the same value (`${instance.name}-worker-${n}`). A step's or invariant's own `labels` filter on a label every scope entry filters, with a value that matches no scope value on instance 1 or 2, such as `{ com.docker.compose.project: myapp }` beside the scope above, can never match anything, so it is refused too (exit 3, ENV-03), whatever `instances.max` is. A specification that still spells a fixed name reads "not found" on every instance; to make such a gap fail loudly, check that your own objects are there in a file placed first on every instance.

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
- `place: every_instance_first` runs a file on every instance before it takes anything from the queue, such as a check of the environment itself, and `every_instance_last` after the queue is empty, such as a check of what everything before it left. They must be listed first and last in the manifest, so one instance runs files in manifest order, and can't be in a group (ENV-04).
- `split: scenarios` puts a file's scenarios in the queue one by one, for a file of many scenarios that don't depend on each other, such as checks of one command's options (feature `manifest.split`). A table runs whole on one instance, since its rows share its setup, its teardown and its `${run.id}`, and a row may read what an earlier row left. Each scenario has its own `${run.id}`, saved values, handles and cookie jars, but Proctor can't tell whether one relies on another having run before it on the same environment, such as through a fixed target, a fixed path in `${instance.dir}` or the application's state: `split` is a promise that review of the manifest makes. An instance runs what it takes in the order it takes it, and the results and the report keep the file's order, each scenario tagged with the instance that ran it; the file is listed under each instance that ran some of it (`instances.runs[].specifications`). A placed or grouped file can't be split (ENV-04), and `proctor diff` lists a file gaining `split` as a weakening (`split_enabled`).

A placed file's scenarios run once per instance: each run is in the report, and the summary counts the scenario once, as FAIL if any run failed, else ERROR, else NOT_RUN, else PASS. On more than one instance, each run of a placed scenario has its own `${run.id}`, which holds the instance's number ([The run id](../reference/specifications.md#the-run-id)), so two instances writing a value built from it never write the same one.

## Several checkouts at once

Runs from several checkouts of one project, such as Git worktrees where agents build side by side, need nothing of their own: each run takes the lowest instance numbers no other run of the project holds, up to `instances.max`, so scripts that derive ports and names from `PROCTOR_INSTANCE` never collide. Runs go on at the same time as long as their instances together stay within `instances.max`, so raise it to let that many run side by side once each instance has its own state, and give each run `--instances`, since one that [chooses](#how-many-instances) can take every number that is free, and the next one then [waits for it](#when-no-number-is-free). Don't wrap `proctor run` in a lock or a wait for a port of your own; the cap already keeps runs apart.

- The numbers live under `$TMPDIR/proctor-instances/<name>/` ([Instance names and folders](environments.md#instance-names-and-folders)), so only runs with the same `TMPDIR` share them. Start every run with the same `TMPDIR`, or keep ports apart some other way, such as a range of ports per checkout in `up`.
- `prepare` runs under one lock for the project, so two checkouts prepare one at a time; keep `prepare` short, since the others wait for it, and say so.
- Each checkout has its own `PROCTOR_SHARED_DIR` and `prepare.log`, so one checkout's build never reaches another's instances ([What the scripts get](environments.md#what-the-scripts-get)).

## Run

```sh
proctor run
proctor run --instances 3
proctor run --instances 3 --rerun-failed last-report.json
```

Proctor starts as many instances as `--instances` says, or as many as it [chooses](#how-many-instances), and puts the selected files in one queue: a group's files as one entry, a split file's scenarios and tables one entry each, and every other file as an entry of its own, largest first by step count, each scenario and each row of a table counting its setup, steps, cleanup and teardown; on one instance the queue keeps manifest order, since there is nothing to balance. Each instance takes the next entry when it finishes the one before, so an instance whose entries end early takes more, and the run needs no durations from earlier runs. Which instance runs which file can differ from one run to the next; while the instances work, the results don't depend on it. A run can't finish sooner than its longest entry: when that is a file of several scenarios or tables none of which relies on another having run before it, `split: scenarios` on its manifest entry lets the instances share them. A run starts no more instances than the queue has entries, and when that is fewer than `--instances` asks for, it says so and why on stderr before anything starts, unless `--brief` is given, such as `proctor run: 1 instance, not the 3 asked for: the selection holds 1 file to share out, and a file runs whole on one instance, unless its manifest entry has split: scenarios`. With more than one instance, Proctor tags progress lines and results with `[instance <n>]`, and a progress line's `[<n>/<total>]` counts the scenarios of the whole run. `--only` and `--rerun-failed` select as usual, and a placed file runs only when the selection holds some of its scenarios.

Each instance starts every driver the selection uses, several at once, since it may take any file, and has its own saved values, cookie jars, invariants and app-log window, and runs its own [fixtures](specifications.md#fixtures), and refreshes their credentials, for its own environment. The terminal's `Drivers:` list shows first, marked `(all instances)`, each driver that is the same program and version on every instance and has no proofs, then each instance's other drivers marked `(instance N)` (feature `run.instances_driver_list`). A `save.secret` value from any instance is scrubbed from every instance's output and from the report. Before it writes the report, Proctor checks that the instances ran every selected scenario once, and each placed scenario once per instance; anything else is an integrity violation (exit 4, ENV-05) naming the scenarios. Checks of the whole suite, such as that every [relation](../reference/specifications.md#state-checks-across-drivers) is used (INT-20), run once over the whole selection, not on what each instance ran. An instance whose `up` fails, or whose binding or drivers can't be used, takes nothing from the queue, so the others run every queued file, and its placed files are NOT_RUN `instance_not_started` with the reason; when no instance starts, every scenario is. An instance that stops, because its environment doesn't become ready, its fixtures, a fixture refresh or a trust, identity or invariant check fail, takes nothing more from the queue, so the others run what is left; what it holds and its placed files are NOT_RUN with that reason, and the run fails (exit 2, or the check's worse code) even when the others ran every queued file. When every instance that started stops, the files none took are NOT_RUN with the reason of the first one that stopped, and when none started, `instance_not_started`. A failing `down` is an error too, since it may have left something behind. The exit code is the worst of all instances' (see [Exit codes](../reference/reports.md#exit-codes)). The report's fields are in [Instances](../reference/reports.md#instances).

An approved transcript replaces the instance's name with `${instance.name}`, its folder with `${instance.dir}` and the scenario's run id with `${run.id}`, so it compares the same on every instance; a value built from `${instance.index}` isn't replaced. Only the text is replaced, never a value that counts it, such as the `Content-Length` of a response whose body echoes `${run.id}`, so such a count holds only while the value's length does. Proctor keeps the length of each the same on every instance and on any number of instances ([The run id](../reference/specifications.md#the-run-id), [Instance names and folders](environments.md#instance-names-and-folders)), with two exceptions: a placed scenario's run id is 3 characters longer than the same scenario's unplaced, so placing a file, or no longer placing it, changes such a count, and the instance's folder is under `$TMPDIR`, whose length differs from one machine to another, so a count of `${instance.dir}` holds only where `TMPDIR` is the same. A file placed on every instance must give the same received transcript or log on each, or the later one is ERROR `transcript_not_written`.

An authoritative run starts its instances with the base commit's environment scripts ([The environment from the base commit](ci-github.md#the-environment-from-the-base-commit)), up to the base commit's `instances.max`, from the same queue. `proctor diff` lists `instances.max` rising above 1, a file leaving its group and a changed or removed `place` as weakenings, and a file joining a group or gaining a place with the other changes (see [`proctor diff`](../reference/diff.md)).

## Repeat what one instance ran

Which instance runs which file changes from run to run, so a failure that needs one file to have run before another on the same instance can come and go. The report keeps what each instance ran, in order: `instances.runs[]` has the instance's `index` and its `specifications`. Give those ids to `--only`, on one instance, to run the same files in the same order again (feature `run.only_order`):

```sh
proctor run --instances 1 --only b,d,a
```

When that fails too, take ids away until only the two files that matter are left. A file with `split: scenarios` is listed under each instance that ran some of it: give the ids of the scenarios that have the instance's number in `scenarios[].instance` instead of the file's.
