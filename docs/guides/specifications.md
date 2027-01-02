# Writing specifications

A specification is a suite of scenarios, and a scenario a list of steps, such as the quick start's `proctor/specs/users.yaml`. A step names a driver's operation in `do`, the identity it acts as, the operation's arguments in `with`, what the answer must hold in `expect`, and the values it `save`s for later steps.

Check a first specification against these rules before you run it. Validation refuses a file that breaks one (exit 3), and [Validation](../reference/specifications.md#validation) has them in full:

- **An identity on every step that can send a credential**, such as every `http.request`; a step that sends none names an identity of type `none`, such as `anonymous` (AUTH-05).
- **A claim on what a 2xx answer holds**, not only its status (EXE-03).
- **A state check after every act**: a later read of what it changed, [tied to the act](../reference/specifications.md#reads-tied-to-the-act), such as reading back the record a POST created (EXE-07).
- **`${run.id}`, a `${uuid.<label>}` or a saved value in every value a scenario writes and later matches**, so what an earlier run left can't match (FIX-05).
- **A read before a destructive act on a fixed target**, such as a DELETE of a path that holds no `${run.id}` or saved value (EXE-09).
- **Setup only for what a verification step also does** (FIX-08).
- **Every specification file in the manifest** (INT-05).
- **A waiver only with a real reason** the rule doesn't matter there; `proctor diff` lists every added waiver as a weakening ([Validation](../reference/specifications.md#validation)).

Run `proctor validate` after each edit; it checks all of these without starting anything. The rest of this page covers what a scenario can do beyond its first steps.

How a scenario's steps run:

```mermaid
flowchart TB
  setup["setup steps"] -->|"all pass"| steps["verification steps, in order"]
  setup -->|"one doesn't pass"| notrun["the scenario's steps don't run: setup_failed"]
  steps -->|"a step FAILs"| afterfail["later acts and computes don't run: earlier_step_failed; later reads still run"]
  steps -->|"a step is ERROR"| aftererr["later steps don't run: earlier_step_errored"]
  steps --> cleanup
  notrun --> cleanup
  afterfail --> cleanup
  aftererr --> cleanup
  cleanup["cleanup acts, whatever happened"] --> inv["environment invariants, when declared"]
  inv -->|"don't hold after a scenario that started clean"| blamed["a PASS becomes ERROR: left_state_behind"]
```

A step that observes can be sampled until its expectations hold (`eventually`), or must keep them at every sample (`consistently`) or at none (`never`):

```yaml
- id: activated
  do: http.request
  identity: anonymous
  with: { method: GET, path: "/api/v1/users/${user_id}" }
  expect:
    equal: { $.status: 200, $.body.data.state: active }
  eventually: { within: 10s, every: 500ms }
```

`eventually` passes at the first sample that holds, also when the state is only passing by, such as a word a terminal program draws and overwrites a moment later. When the state must last:

- on `cli.screen`, claim `at_least: { $.settled_ms: 500 }` in the same step, so it judges the screen once the program has stopped drawing
- anywhere else, make the same read again in the next step with `consistently`, for as long as the state must hold

`consistently` and `never` take `for` instead of `within`. A step that acts can't be sampled (TIME-11), and the window and interval are bounded by `time_limits` in `proctor.yaml`. Samples are due every `every` from the first and at the window's end, so a check schedules 1 + window ÷ `every`, rounded up, samples, and more than 1000 is refused (TIME-07): `within: 250s` with `every: 250ms` schedules 1001. The last sample always runs, and it decides the step however late it is read: a sample counts by when it is due, not by when its answer comes, since leaving a late one out would let a slow machine pass a check it never made. A failed `consistently` step whose sample answered after the window says when it was due and when the answer came; when what it reads may change right after the window, give `for` a margin, such as `3s` for a state that lasts 4 seconds. A sample that overruns due times is followed at once by one for the latest, and the missed ones are counted in the step's `samples_skipped` (TIME-08). A passing `consistently` or `never` step has a `notice` in the JSON report, and the run prints one `Note:` line counting them, because samples can't see a change between them or after the window (TIME-05). Once a failure skipped one of the scenario's acts, each of the three takes one sample ([Reading a failed run](failures.md#2-find-the-first-failing-step)).

## Checking that a refused act changed nothing

An act the application must refuse, such as a request answered 400 or a command that exits 1, still needs a state check (EXE-07), and its read must be [tied to the act](../reference/specifications.md#reads-tied-to-the-act). A refused act sends nothing the state should hold, so read the state before the act, save it, and expect the same after it:

```yaml
steps:
  - id: before
    do: cli.run
    with: { command: work }
    expect: { equal: { $.exit_code: 0, $.stdout_json.entries: [] } }
    save: { listing: $.stdout_text }
  - id: new
    do: cli.run
    with: { command: new, args: [] }
    expect: { equal: { $.exit_code: 1 }, contains: { $.stdout_text: "-n flag is required" } }
  - id: nothing-written
    do: cli.run
    with: { command: work }
    expect: { equal: { $.exit_code: 0, $.stdout_json.entries: [], $.stdout_text: "${listing}" } }
```

The saved value ties the read to this run, and the equality shows the act changed nothing the read sees. When the act sends a name, such as `-n demo`, a claim that no record has it, `none: { $.stdout_json.entries: { name: demo } }`, ties the read too.

An act that sends nothing the read could look for, such as one that adds an application's default items, is tied the other way round: make the same read before the act, expecting that nothing is there, and after it, expecting that it is. A `none` claim before and an `any` claim after, `length` 0 before and an element after, or `absent` before and a value after, on the same path, tie the read, and so do the reverse for an act that removes something ([Reads tied to the act](../reference/specifications.md#reads-tied-to-the-act)):

```yaml
steps:
  - id: before
    do: http.request
    identity: alice
    with: { method: GET, path: /api/items }
    expect: { equal: { $.status: 200 }, none: { $.body.items: { name: widget } } }
  - id: seed
    do: http.request
    identity: alice
    with: { method: POST, path: /api/items/defaults }
    expect: { equal: { $.status: 204 }, absent: [$.body, $.body_text] }
  - id: after
    do: http.request
    identity: alice
    with: { method: GET, path: /api/items }
    expect: { equal: { $.status: 200 }, any: { $.body.items: { name: widget, kind: tool } } }
```

## Two people at once

Some faults show only when two people act in the same moment: an admin removes a member while that member still writes. `http.burst` sends both requests at once, and each copy says what it does differently and who sends it ([Requests at once](../reference/drivers/apis.md#requests-at-once)):

```yaml
- id: team
  do: api.request
  identity: admin
  with: { method: POST, path: /api/teams, body: { id: "t-${run.id}", members: [ben] } }
  expect: { equal: { $.status: 201, $.body.id: "t-${run.id}" } }
- id: race
  do: api.burst
  identity: admin
  with:
    method: DELETE
    path: "/api/teams/t-${run.id}/members/ben"
    copies:
      - {}
      - { method: POST, path: "/api/teams/t-${run.id}/notes", identity: ben, body: { text: hello } }
  expect:
    equal: { "$.answers[0].status": 204 }
    matches: { "$.answers[1].status": "201|403" }
- id: after
  do: api.request
  identity: admin
  with: { method: GET, path: "/api/teams/t-${run.id}" }
  expect: { equal: { $.status: 200, $.body.id: "t-${run.id}", $.body.members: [], $.body.notes: [] } }
```

Both answers to the note are right, since either request may come first. What must hold in both cases is what the last step reads: the member is gone, and so is what they wrote.

One pass doesn't prove that the race can't happen: it shows that it didn't happen this time.

## Scenarios for one system

A scenario that can only pass on some systems, such as one that reads what `systemctl` says about the application's service, lists them in `os`, from the systems Proctor is released for, `linux` and `darwin` (feature `spec.os`):

```yaml
- id: SVC-001
  name: the service unit runs the daemon
  os: [linux]
  steps:
    - id: status
      do: cli.run
      with: { command: unit-status }
      expect:
        equal: { $.exit_code: 0 }
        contains: { $.stdout_text: "active (running)" }
```

`os` is the system `proctor` itself runs on, also when the binding runs the cli driver's commands in a [container](../reference/drivers/programs.md#commands-in-a-container). Leave it out of a scenario whose commands always run in a Linux container: it passes on a Mac too.

A table takes `os` too, for all its rows. On a system `os` doesn't list, the scenario is NOT_RUN `os_not_listed`, with the message `runs only on linux (os); this run is on darwin`, and a driver that only such scenarios use isn't started, unless an invariant, a fixture, the identity check or a relation names it, another driver takes its policy, or it is a `fake` driver, whose fake the application may call. A local run whose only scenarios that didn't pass are NOT_RUN `os_not_listed` exits 0 as `partial`, and its `RESULT` line says how many didn't run and why; it isn't a full pass, so an authoritative run exits 2 and `proctor report verdict` refuses the report: run the suite in CI on a system every scenario lists, or keep the scenarios of each system in a suite of their own. A `validate` that passes ends with a note that says how many scenarios don't run on this system, and its exit code stays 0 (feature `validate.os_note`). `proctor mutate` runs every scenario, so a baseline with such a scenario is ERROR. An empty `os`, a system outside that list or one named twice is refused (exit 3, EXE-18), and `proctor diff` lists an `os` added, or a system it lost, as `os_narrowed` ([`proctor diff` kinds](../reference/diff.md#proctor-diff-kinds)).

## Step timeouts

A step waits 10 s for each call, or `time_limits.max_call` when that is shorter, in `run` and `mutate` alike. A step whose driver's policy sets a limit for the call, such as a [cli command's `timeout`](../reference/drivers/programs.md#cli-checks), waits that limit instead. A slow one can set its own `timeout`, and `time_limits.max_call` in `proctor.yaml` bounds it:

```yaml
# proctor/proctor.yaml
time_limits: { max_call: 120s }
```

```yaml
- id: start
  do: http.request
  identity: alice
  timeout: 120s
  with: { method: POST, path: /api/exports, body: { name: "x-${run.id}" } }
  expect:
    equal: { $.status: 202, $.body.state: started }
# ... and a later step that reads the export it started (EXE-07)
```

`max_call` defaults to 60 s. Validation refuses (exit 3, TIME-13) a step timeout longer than it or than its driver's limit for the call ([a cli command's `timeout`](../reference/drivers/programs.md#cli-checks), a [cassandra](../reference/drivers/databases.md#cassandra-checks), [mongodb](../reference/drivers/databases.md#mongodb-checks), [mysql](../reference/drivers/databases.md#mysql-checks) or [postgres](../reference/drivers/databases.md#postgresql-checks) connection's `timeout`, [a sqlite database's `timeout`](../reference/drivers/databases.md#sqlite-checks), or [a lambda function's `timeout` and 2 s](../reference/drivers/aws.md#lambda)), zero, negative or without a unit, and a driver's limit longer than it for a step without a timeout of its own, so the longest wait is always in a protected file. `proctor diff` lists a raised `max_call` as `max_call_longer`, a step timeout added, raised or removed as `step_timeout_longer` (a lowered one is a changed expectation), and a longer limit in a driver's policy as `driver_timeout_longer`.

The driver gets the step's timeout as its deadline. One that answers in time with a timeout of its own is ERROR `timeout`, and the run goes on. One that doesn't answer within a second after the deadline, or crashes, is stopped with every process it started, so nothing it began can act later, and the step is ERROR `timeout` or `driver_failed`. When a driver stops or breaks the protocol before it answers, as a Go driver does when it panics, the message, the step's or that of a failed hello, configure, validation, ready check, proof or close, ends with `; its stderr:` and one line of the driver's stderr: its first line starting `panic:` or `fatal error:`, or else its last line that isn't indented, scrubbed of secrets as the report is and cut at 240 bytes (feature `drivers.crash_stderr`); the report's `drivers[].stderr` keeps the rest. An official driver that didn't answer in time leaves what is needed to find out why: before Proctor stops it, which this delays by at most 4 s, `drivers[].stderr` gets a `proctor:` line with the driver's process state and each program it was running, by name, process ID, state and running time, without arguments, and then the stacks of all its goroutines, scrubbed as the rest is, the start of a secret in a program's name that Linux cut to 15 characters too; the step's message says so (feature `drivers.silent_stacks`) and names the computer's load. An official driver that doesn't answer in time while Proctor checks the steps, before anything runs, is started again and asked about that step once more; the end of the output and the report's `drivers[].restarts` name the restart, and only a second silence ends the command with exit 2 (feature `drivers.restart_in_check`). A repository driver can be in any language, and one in its image isn't a process of this machine, so Proctor asks neither for its stacks: have it write to stderr what it is doing. Before the next scenario, or before the environment invariants after this one, Proctor starts the driver again with the same policy, connection and secrets, and goes on only if its hello, operations, policy entries and proofs match the first start's and it reports ready; the row or scenario it stopped in stays ERROR and isn't run again. An official driver stopped in a table's row is started again before the table's next row (feature `drivers.restart_in_table`), since what a row opened is closed at its end. Two kinds are started again only after the table's last row, so the rows between that use them are ERROR `driver_failed`: a repository driver, which may remember something from an earlier row or the table's setup, and `totp`, which remembers the codes it gave out. A driver can also stop while Proctor closes a handle after the scenario's steps, such as one that crashes on `close` or doesn't answer it within the call timeout and a second, and is started again the same way. The report's `drivers[].restarts` and the end of the terminal output name the step it stopped at, or the close, as `<scenario>/close <handle>`, and the scenario it was started again before, and that step's message, or the handle's close message, says whether it was started again. When it can't be started again, every later scenario that uses it is NOT_RUN `driver_stopped`, and the terminal says why once.

## Pacing and repeating a step

A step can pause before it is sent, with `wait`, and be sent several times, with `repeat`. A lockout after five wrong codes is one step sent five times, then a step that finds the account locked, and a read of the challenge that is the state check of both (EXE-07):

```yaml
- id: wrong-code
  do: http.request
  identity: anonymous
  with: { method: POST, path: /api/verify, body: { challenge: "${challenge}", code: "00000${repeat.index}" } }
  repeat: { times: 5, every: 200ms }
  expect:
    equal: { $.status: 403, $.body.code: invalid_code }
- id: locked-out
  do: http.request
  identity: anonymous
  wait: 1s
  with: { method: POST, path: /api/verify, body: { challenge: "${challenge}", code: "${valid_code}" } }
  expect:
    equal: { $.status: 423, $.body.code: locked }
- id: challenge-locked
  do: http.request
  identity: anonymous
  with: { method: GET, path: "/api/verify/${challenge}" }
  expect:
    equal: { $.status: 200, $.body.state: locked }
```

`wait: <duration>` pauses before the step is sent, once, and is at most `time_limits.max_window` (TIME-15). It is for what the application measures in time, such as a rate limit's window or a debounce. It checks nothing: it adds no assertion and no TIME-05 notice. A pause written as `consistently` on a read nobody needed claims a check that wasn't wanted, so write it as `wait`; a wait for something to happen is `eventually` on the read that shows it ([Wait for the sign before you act](any-machine.md#wait-for-the-sign-before-you-act)). A step that isn't sent, such as an act after an earlier failure, doesn't wait, and an interrupt during the wait makes the step ERROR `aborted` with nothing sent. The report gives the time paused as the step's `waited_ms`, and the run prints one `Note:` line with the number of steps that paused and the total. The step's line, in a run's terminal output and in `proctor report show`, ends `[waited 300ms]` (feature `report.show_pacing`).

`repeat: { times: N, every: <duration>, check: each | last }` sends the step `times` times, from 2 to 1000, a fixed limit. Each repetition is due `every` after the one before, counted from the first, and one that overruns is followed at once; without `every` they are sent back to back. `every` is at least `100ms`, and the repetitions span at most `time_limits.max_window` from the first to the last (TIME-15). A step that observes may repeat too, for a read the application counts, such as a rate-limited `GET`; a read that must keep holding for a time is `consistently`.

- `${repeat.index}` is the repetition's number, from 1, in the step's `with` and `expect`; a whole reference is a number, sent as text where the operation takes only text. Anywhere else, or in a step without `repeat`, it is refused (exit 3, EXE-17).
- With `check: each`, the default, every repetition must meet the expectations. The first that doesn't fails the step, whose message names it, such as `repetition 3 of 5 didn't meet the expectations; the 2 after it weren't sent`, and the later ones aren't sent. With `check: last`, only the last repetition is judged, for an application whose earlier answers can vary; the earlier ones are sent and recorded, unjudged. Either way a repetition that errors, or whose answer holds a known secret, stops the step there.
- `save` takes the last repetition's values; a secret save hides what each repetition captured, as for any step.
- A repeated step is one step for validation: one later state check covers every repetition (EXE-07), and so do one guarding read and one `waive` (EXE-07, EXE-09, FIX-05).
- The report's step has `repetitions`, one per repetition sent; its `assertions` and `evidence` come from the repetition its result rests on, the one that didn't pass or else the last. The step's line, in a run's terminal output and in `proctor report show`, ends with how many were sent, `[3 repetitions]`, or `[5 repetitions, 4 unjudged]` with `check: last`, and the message under it names the repetition that didn't pass, as above (feature `report.show_pacing`). A transcript lists each repetition's `with` and `fact` under the step's `repetitions`.
- Validation refuses (exit 3, EXE-17) `repeat` in cleanup and teardown, together with `eventually`, `consistently` or `never`, with `as`, on a step that computes, a `times` below 2 or above 1000, and a `check` other than `each` and `last`. An invariant can't `wait` or `repeat` (INV-01).

A table of one step takes `wait` and `repeat` beside its `do`, and a table with `steps` takes them on each step. `proctor diff` lists an added or longer `wait` (`step_wait_longer`), a lowered `times` or a removed `repeat` (`repeat_times_lower`), and a switch to `check: last` (`repeat_checks_last`) as weakenings, and an added `repeat` (`repeat_added`) and a changed `every` (`repeat_every_changed`) with the other changes ([diff kinds](../reference/diff.md#proctor-diff-kinds)). Features `step.wait` and `step.repeat`.

## Tables

A table can carry `eventually`, `consistently` or `never`, `timeout`, `wait` and `repeat`, as a scenario's step does; each row is sampled on its own (TBL-08):

```yaml
tables:
  - id: settled
    name: each export settles
    do: http.request
    identity: alice
    with: { method: GET, path: "/exports/${row.id}" }
    expect:
      equal: { $.status: 200, $.body.state: done }
    eventually: { within: 10s, every: 500ms }
    columns: [case, id]
    rows:
      - [csv, "${csv_export}"]
      - [pdf, "${pdf_export}"]
```

A row that acts (a POST that isn't a declared read) can't be polled and is refused by name (TIME-11); a mistake in the values is reported once for the table.

### Rows of several steps

A row built from `do` and `expect` is one step, so a row that acts has no later step to check what it changed (EXE-07). With `steps`, each row runs a list of steps, in order, as its own scenario, and `${row.<column>}` fills in each step's `identity`, `variant`, `with` and `expect`:

```yaml
tables:
  - id: KV-T01
    name: a stored value reads back
    setup:
      - id: init
        do: cli.run
        with: { command: init }
        expect: { equal: { $.exit_code: 0 } }
    steps:
      - id: put
        do: cli.run
        with: { command: put, args: ["${row.key}", "${row.value}-${run.id}"] }
        expect: { equal: { $.exit_code: 0 } }
      - id: read
        do: cli.run
        with: { command: get, args: ["${row.key}"] }
        expect: { equal: { $.exit_code: 0, $.stdout_json.value: "${row.value}-${run.id}" } }
    cleanup:
      - id: remove
        do: cli.run
        with: { command: del, args: ["${row.key}"] }
        expect: { equal: { $.exit_code: 0 } }
    teardown:
      - id: wipe
        do: cli.run
        with: { command: wipe }
        expect: { equal: { $.exit_code: 0 } }
    columns: [case, key, value]
    rows:
      - [kv_a, a, alpha]
      - [kv_b, b, beta]
```

A row's steps are checked as a scenario's are: a later step of the row checks an act's state (EXE-07), FIX-05 and EXE-09 look across the table's rows as they do for rows of one step, and each step can have its own `eventually`, `timeout`, `save` (the value is the row's own), `waive` (a waiver can name its `rows`), and `as` and `on` for a handle that the row's later steps and cleanup use. The report and the terminal name a step `case <case id> <step id>`; `--only` takes a case id, a transcript is approved per case, and a mutant's `killed_by` names cases. Rows share the table's `${run.id}`, so build what a row creates from its cells as well, or from a [`${uuid.<label>}`](#uuids-the-application-requires) that only the row's steps use, which each row makes anew. A table with `steps` can't also have `do`, `identity`, `variant`, `with`, `expect`, `eventually`, `consistently`, `never`, `timeout`, `wait`, `repeat` or `waive`, which go on its steps (TBL-01); every column but the case id must be used by the `identity`, `variant`, `with` or `expect` of one of the steps (TBL-01), and `${row...}` anywhere else in a step, such as `save` or `eventually`, is refused (TBL-05), both exit 3. Feature `tables.steps`.

### Setup, cleanup and teardown

A table's `setup` runs once, before its first row. `cleanup` runs after each row, as a scenario's does (see [Cleanup](#cleanup)), and can undo what that row made: `${row.<column>}` fills in its `identity`, `variant`, `with`, `expect`, `expect_one_of` and `retry`'s `while`, and it can use the values the row saved (feature `tables.cleanup_row`). `teardown` runs once, after the table's last row, to undo what `setup` made. A run of only some rows, such as with `--only`, runs teardown after the last of them, or, when that row doesn't run, on its own once setup has run.

Teardown steps follow cleanup's rules: they run whatever happened, a failed setup included; one that fails turns the row it ran after from PASS into ERROR `cleanup_failed`, and is reported apart like a cleanup step; a destructive act on a fixed target that EXE-09 accepts because earlier steps guard it is NOT_RUN `cleanup_unguarded` after a step of the table didn't pass or an earlier row's handle didn't close ([Handles](../reference/driver-protocol.md#handles)), unless only setup steps guard it and one of them passed. The report lists them in that row's `steps`, with `phase: teardown`, and the terminal as `case <case id> teardown <step id>`, the case being that row's, as it names a table's setup and cleanup steps `case <case id> setup <step id>` and `case <case id> cleanup <step id>`; they aren't in the row's transcript. Validation refuses (exit 3) `${row...}` and a value a row's step saves in teardown (TBL-05), a teardown that opens or uses a handle (HND-08), an `unless_passed` there that doesn't name a setup step and an empty teardown (EXE-14). Feature `tables.teardown`.

Since setup runs once, a cleanup step that undoes it leaves the later rows without it. Validation refuses (exit 3, TBL-09) a cleanup step that acts destructively on the same target in every row, using no `${row...}` and no value a row saves, when a setup step acts on that target, as the drivers report their targets, or the target is built from a value setup saves (feature `tbl09.cleanup_undoes_setup`). It sees only what the drivers report: a cleanup act its driver doesn't call destructive, or one whose target is named differently from the setup's, isn't caught, so put what undoes setup in `teardown`.

`proctor diff` lists a removed teardown step as `cleanup_step_removed`, and a step moved between cleanup and teardown as a changed `phase`.

### Coverage

A table can claim to cover every combination of some dimensions, such as every route × every refused method (TBL-07). The dimensions and the sets of combinations live in a protected file that `proctor.yaml` names, and a table names its set with `covers`:

```yaml
# proctor/proctor.yaml
dimensions: dimensions.yaml
```

```yaml
# proctor/dimensions.yaml
version: 1
dimensions:
  post_routes: [/api/add-item, /api/remove-item, /api/login]
  other_methods: [PUT, DELETE, PATCH]
sets:
  missing_key:
    columns: { route: post_routes }
    except:
      - cells: { route: /api/login }
        reason: "/api/login signs in without a key; login.yaml checks it"
  wrong_method:
    columns: { route: post_routes, method: other_methods }
```

```yaml
tables:
  - id: CART-T05
    name: a POST route refuses PUT, DELETE and PATCH
    do: http.request
    identity: alice
    with: { method: "${row.method}", path: "${row.route}", body: {} }
    expect:
      equal: { $.status: 405 }
    waive:
      EXE-07: a refused method changes nothing; CART-001 to CART-004 check what these routes store
      EXE-09: each route refuses the method before it reads or removes anything
    covers: wrong_method
    columns: [case, route, method]
    rows:
      - [t05_put_add_item, /api/add-item, PUT]
      - [t05_delete_add_item, /api/add-item, DELETE]
      # ... a row for each other combination of wrong_method
```

A row built from `do` is one step, so a row that acts, as each row of CART-T05 does, has no later step to check what it changed (EXE-07), and a `PUT` or `DELETE` on a fixed route is destructive (EXE-09). A table that checks a refusal waives both with its reasons, as here, or gives each row `steps`, with a read before the refused request and the same read after it ([Checking that a refused act changed nothing](#checking-that-a-refused-act-changed-nothing)).

Across the tables that cover a set (in any listed file), every combination of the set's dimensions, minus its `except` entries, must have exactly one row. A matrix too large to run whole can be sampled: a set's `mode` asks for less than every combination.

```yaml
# proctor/dimensions.yaml
sets:
  config_matrix:
    columns: { os: systems, shell: shells, locale: locales }
    mode: pairwise
```

- `each_combination`, the default: every combination has exactly one row.
- `pairwise`: every pair of values from two of the set's columns is in at least one row, so a few rows can cover thousands of combinations. It needs at least two columns.
- `each_value`: every value of each column is in at least one row.

In the two sampled modes rows may repeat a combination. An `except` entry still names one whole combination, and a value or a pair needs a row unless every combination that holds it is excepted. Validation fails (exit 3, TBL-07) on:

- a missing combination, named as `no row for (route="/api/remove-item", method="PATCH")` after a line with the count; in a sampled mode, a missing pair or value, named as `no row has (os="linux", shell="zsh")` or `no row has (locale="de")`; at most 50 are listed per set, then the number left;
- in `each_combination`, a combination with two rows (both are named); in every mode, a covered cell that isn't a value of its dimension;
- `covers` naming an unknown set, a column the table lacks, its case id column, or a column the step isn't built from (only `identity`, `variant` and `with` count, of one of the steps for a table with `steps`);
- a set no table covers, a dimension no set uses, a repeated or non-scalar value, a `mode` that isn't one of the three, `pairwise` on one column, and a set of more than 100,000 combinations in `each_combination` or 100,000 pairs in `pairwise`;
- an exception that names a value outside its dimension, leaves out a column, repeats another, also has a row, or has no reason.

Values are compared as written, before `${...}` is replaced, and with their YAML type, so `"7"` isn't `7`. Only tables cover sets: a table's covered cells are what its steps are sent, which validation checks, while a scenario could only claim a combination that nothing ties to what it does; write such scenarios as a table with `steps` instead. `proctor diff` lists a value no longer in a dimension, or a column that now takes a dimension without it, as `dimension_value_removed`; a removed set, set column, `dimensions` key or table `covers` as `coverage_dropped`; a new exception as `coverage_exception_added`; and a weaker `mode` (`each_combination`, then `pairwise`, then `each_value`) as `coverage_mode_weakened`. A removed row is listed as `table_row_removed`, and when it leaves a combination, pair or value without a row, validation refuses it. Adding a value, a set or a column only adds checks. Feature `tables.covers_modes`.

### A row for each state and move

A thing that goes through a few states, such as an order, fits in one table: a row for each move in each state. An allowed move leads to the next state. A forbidden one is refused and leaves the state as it was:

```yaml
# proctor/dimensions.yaml
version: 1
dimensions:
  states: [open, paid, shipped, cancelled]
  moves: [pay, ship, cancel]
sets:
  order_moves:
    columns: { from: states, move: moves }
```

```yaml
tables:
  - id: ORDER-T01
    name: a move works only in the states it belongs to, and a refused one changes nothing
    steps:
      - id: reach
        do: app.run
        with: { command: reach, args: ["${uuid.order}", "${row.from}"] }
        expect: { equal: { $.exit_code: 0 } }
      - id: move
        do: app.run
        with: { command: move, args: ["${row.move}", "${uuid.order}"] }
        expect: { equal: { $.exit_code: "${row.exit}", $.stdout_json.answer: "${row.answer}" } }
      - id: after
        do: app.run
        with: { command: show, args: ["${uuid.order}"] }
        expect: { equal: { $.exit_code: 0, $.stdout_json.state: "${row.after}" } }
    covers: order_moves
    columns: [case, from, move, exit, answer, after]
    rows:
      - [open-pay, open, pay, 0, done, paid]
      - [open-ship, open, ship, 1, wrong_state, open]
      - [open-cancel, open, cancel, 0, done, cancelled]
      - [paid-pay, paid, pay, 1, wrong_state, paid]
      - [paid-ship, paid, ship, 0, done, shipped]
      - [paid-cancel, paid, cancel, 0, done, cancelled]
      - [shipped-pay, shipped, pay, 1, wrong_state, shipped]
      - [shipped-ship, shipped, ship, 1, wrong_state, shipped]
      - [shipped-cancel, shipped, cancel, 1, wrong_state, shipped]
      - [cancelled-pay, cancelled, pay, 1, wrong_state, cancelled]
      - [cancelled-ship, cancelled, ship, 1, wrong_state, cancelled]
      - [cancelled-cancel, cancelled, cancel, 1, wrong_state, cancelled]
```

- `reach` is a script of yours under `proctor/` that makes a new order and brings it to the state with the application's own moves.
- `covers` makes validation refuse the table when a state and move has no row ([Coverage](#coverage)).
- Write the rows from the requirement, not from the code, or they agree with its bugs.

The table tries each move once, in a state reached one way, and every `proctor run` runs it, in the pipeline too. When a bug could depend on the way there, or on several orders at once, let `proctor discover` try long mixed sequences with [`states` and `moves`](discovery.md#states-and-forbidden-moves). It runs only locally, so it doesn't replace the table.

## Cleanup

A scenario or a table can list `cleanup:` acts, which run after its steps whatever happened, a failed setup included; a table's cleanup runs once after each row, and its [teardown](#setup-cleanup-and-teardown) once after its last row (EXE-14):

```yaml
- id: ORD-010
  name: A placed order can be read
  steps:
    - id: place
      do: http.request
      identity: anonymous
      with: { method: POST, path: /api/orders, body: { note: "o ${run.id}" } }
      expect: { equal: { $.status: 201, $.body.state: pending } }
      save: { order: $.body.id }
    - id: check
      do: http.request
      identity: anonymous
      with: { method: GET, path: "/api/orders/${order}" }
      expect: { equal: { $.status: 200, $.body.state: pending } }
  cleanup:
    - id: cancel
      do: http.request
      identity: anonymous
      with: { method: POST, path: /api/cancel-order, body: { id: "${order}" } }
      expect: { equal: { $.status: 200 } }
```

A cleanup step that fails turns a passing scenario into ERROR `cleanup_failed`; a failing scenario stays FAIL, with its `first_failure`, and the cleanup is reported apart (`cleanup` and `cleanup_failure` in the report, a `cleanup <result>` line in the terminal and on the progress line). A cleanup step that needs a value whose step didn't run, or a handle that isn't open, is NOT_RUN with nothing sent. A destructive act on a fixed target that EXE-09 accepts because earlier steps guard it is sent when every earlier step passed, and after a failure only when one of the steps that guard it passed and none failed; otherwise it is NOT_RUN `cleanup_unguarded`, with a message naming them, since a guard that failed may have found someone else's data and one that didn't run checked nothing. So a step that fails elsewhere doesn't keep it from removing what the scenario made. A guard in an earlier row of a table counts only when every earlier step passed and every earlier row's handles closed ([Handles](../reference/driver-protocol.md#handles)). One that waives EXE-09 is always sent. An environment thrown away after the run doesn't change this: during the run a fixed target can hold what another scenario left. Cleanup steps act, or observe with `eventually` to wait until an act took effect: a step that observes without `eventually`, `consistently`, `never`, `save`, an EXE-07 waiver, `as` and credential variants are refused there (exit 3, EXE-14), an act can't wait with `eventually` (TIME-11) but can [retry a busy answer](#busy-answers-and-other-outcomes), and they need no state check (EXE-07). A waiting step's expectations count only toward the cleanup's result, like any cleanup step's: when they aren't met within `eventually.within` (at most `time_limits.max_window`), a passing scenario becomes ERROR `cleanup_failed` and a failing one stays FAIL. Cleanup steps run inside the scenario's app-log window and appear in its transcript. After an interrupt the drivers are stopped, so the cleanup is NOT_RUN `aborted`. `proctor diff` lists a removed cleanup step (`cleanup_step_removed`), a verification step moved into cleanup (`step_moved_to_cleanup`) and a loosened cleanup expectation as weakenings. With `eventually`, a teardown such as "stop, wait until stopped, delete" fits in cleanup:

```yaml
  cleanup:
    - id: stop
      do: http.request
      identity: anonymous
      with: { method: POST, path: "/api/sessions/${session}/stop" }
      expect: { equal: { $.status: 202 } }
    - id: stopped
      do: http.request
      identity: anonymous
      with: { method: GET, path: "/api/sessions/${session}" }
      eventually: { within: 30s, every: 1s }
      expect: { equal: { $.status: 200, $.body.state: stopped } }
    - id: delete
      do: http.request
      identity: anonymous
      with: { method: DELETE, path: "/api/sessions/${session}" }
      expect: { equal: { $.status: 204 }, absent: [$.body, $.body_text] }
```

A teardown kept as steps is evidence, but it doesn't run once an earlier step fails. To free what the scenario created then, add a fallback cleanup step with `unless_passed`, naming the setup or verification step it stands in for:

```yaml
- id: SES-010
  name: A started session can be stopped
  steps:
    - id: start
      do: http.request
      identity: anonymous
      with: { method: POST, path: /api/sessions }
      expect: { equal: { $.status: 201 }, present: [$.body.id] }
      save: { session: $.body.id }
    - id: stop
      do: http.request
      identity: anonymous
      with: { method: POST, path: "/api/sessions/${session}/stop" }
      expect: { equal: { $.status: 202, $.body.state: stopping } }
    - id: stopped
      do: http.request
      identity: anonymous
      with: { method: GET, path: "/api/sessions/${session}" }
      expect: { equal: { $.status: 200, $.body.state: stopped } }
  cleanup:
    - id: stop-fallback
      unless_passed: stop
      do: http.request
      identity: anonymous
      with: { method: POST, path: "/api/sessions/${session}/stop" }
      expect: { equal: { $.status: 202 } }
```

When the named step passed, the cleanup step is NOT_RUN `cleanup_not_needed` and nothing is sent. It doesn't count against the scenario: the scenario keeps its result, `cleanup_failure` stays empty, and later cleanup steps run as if it had passed; the summary's step counts list it as not run. The cleanup's own result (`cleanup` in the report, `cleanup <result>` in the terminal and on the progress line) comes from the cleanup steps that were needed, and is `NOT_NEEDED` when none was. When the named step failed, errored or didn't run, the cleanup step runs under every rule above. In a table, it names a setup step of the table or a step of the row (`case` for a row built from `do`), and is decided for each row; in teardown, it names a setup step. Validation refuses (exit 3, EXE-14) `unless_passed` outside cleanup, an empty or null one, one naming a cleanup step or no step, and one on a destructive act on a fixed target that an earlier step guards, which `cleanup_unguarded` would hold back whenever `unless_passed` lets it run: target `${run.id}` or a saved value instead. Feature `cleanup.unless_passed`. `proctor diff` lists adding `unless_passed` to a cleanup step (`cleanup_made_conditional`) and changing the step it names (`cleanup_condition_changed`) as weakenings, since the step then runs less often; a new cleanup step with it isn't one.

### Busy answers and other outcomes

A cleanup act sent while the application still finishes an earlier request, such as one that overran its call deadline, may be refused as busy. `retry` sends it again while its answer matches `while`, every `every` (default 500ms) for at most `within`, and `expect` judges the first answer that doesn't match `while`. An answer that still matches `while` when `within` ends means the act never got through, so the step fails, whatever `expect` says of that answer (feature `cleanup.retry_busy_fails`). `expect` names the answer after the busy one, and validation refuses a step whose every accepted answer matches `while` (EXE-15):

```yaml
  cleanup:
    - id: remove
      do: http.request
      identity: anonymous
      with: { method: DELETE, path: "/api/sessions/${session}" }
      retry: { while: { equal: { $.status: 429 } }, within: 30s, every: 1s }
      expect: { equal: { $.status: 204 }, absent: [$.body, $.body_text] }
```

A cleanup step may also accept one of several outcomes, when the scenario can leave its resource in more than one valid state, such as already removed: `expect_one_of` lists two or more expectations and passes on the first that holds; when none does, the step fails and the report shows every one's assertions, each target prefixed `expect_one_of[<n>]`:

```yaml
  cleanup:
    - id: remove
      do: http.request
      identity: anonymous
      with: { method: DELETE, path: "/api/sessions/${session}" }
      expect_one_of:
        - { equal: { $.status: 204 }, absent: [$.body, $.body_text] }
        - { equal: { $.status: 404, $.body.error: not_found } }
```

The driver checks each alternative as it checks `expect`. Both keys are only for cleanup steps, since a verification step states the one outcome it checks; `retry` is only for acts, can't go with `eventually`, keeps to `time_limits` like `eventually` (TIME-07), and its step reports how many times it was sent in `samples` (EXE-15, EXE-16, exit 3). The two may be combined. `proctor diff` lists an outcome added to `expect_one_of` as a weakening (`cleanup_outcome_added`) and a changed `retry` with the other changes. Features `cleanup.retry` and `cleanup.expect_one_of`.

## Files a command wrote

A command that writes files, such as a generator, is checked by reading what it wrote back. A cli `observe` command that runs a shell script to print a folder or a file as JSON works, but each such script must parse YAML or a `.env` file itself and guard against symbolic links: one that runs `cat` on a link the command left can print a file from anywhere on the machine into the report. The [fs driver](../reference/drivers/programs.md#file-checks) reads instead, inside the folders its policy names, and never follows a link:

```yaml
# proctor/proctor.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        new:
          program: bin/mytool
          args: [new]
          kind: act
          targets: [project]
          extra_args: 1
          env: [WORK_DIR]
  files:
    official: fs
    policy:
      roots: [work]
relations:
  - act: { driver: cli, target: project }
    shows:
      - { driver: files, target: root/work }
```

```yaml
- id: create
  do: cli.run
  with: { command: new, args: ["app-${run.id}"] }
  expect:
    equal: { $.exit_code: 0 }
- id: layout
  do: files.tree
  with: { root: work, path: "app-${run.id}", exclude: [.git] }
  expect:
    any: { $.entries: { path: cmd/main.go, type: file } }
    none: { $.entries: { type: symlink } }
- id: compose
  do: files.read
  with: { root: work, path: "app-${run.id}/compose.yaml", format: yaml }
  expect:
    equal: { $.yaml.services.api.image: "app-${run.id}:dev" }
- id: env
  do: files.read
  with: { root: work, path: "app-${run.id}/.env", format: dotenv }
  expect:
    equal: { $.dotenv.APP_ENV: development }
    present: [$.dotenv.DB_PASSWORD]
```

The binding gives the cli command's `WORK_DIR` and the root `work` the same folder outside the repository (`values: { WORK_DIR: /tmp/work }` and `roots: { work: /tmp/work }`), and the relation says that the command's writes show in that root, so the reads count as its state check (EXE-07). `DB_PASSWORD`'s value is hidden in the report, as every value under a name holding `password` is.

A command that removes or overwrites files at a fixed path, such as `rm -rf` of a configuration folder, is `destructive: true` and needs an earlier read of what it destroys (EXE-09). An fs read of that folder is the guard when a relation names the command's target as written, arguments included: see [Guards across drivers](../reference/specifications.md#guards-across-drivers).

## Environment invariants

A scenario that fails part-way can leave behind what it created, and the scenarios after it then fail for that reason alone. Declare in `proctor.yaml` the state that must hold between scenarios, as read-only checks:

```yaml
invariants:
  - id: no-sessions
    do: http.request
    identity: anonymous
    with: { method: GET, path: /api/sessions }
    expect: { equal: { $.status: 200, $.body.count: 0 } }
```

Files a scenario leaves in a folder that several scenarios share are found the same way, with [`files.tree`](../reference/drivers/programs.md#file-checks) of an fs driver named `files`:

```yaml
invariants:
  - id: shared-folder-empty
    do: files.tree
    with: { root: work, exclude: [.keep] }
    expect: { equal: { $.entries: [] } }
```

`exclude` names what belongs there, and `equal` on `$.entries` rather than `$.count` makes the failure list each file left, under the scenario that left it.

Proctor checks every invariant before the first scenario and after each scenario and table row that ran, after its cleanup:

- If one doesn't hold after a scenario that started in a clean environment, the scenario left state behind: a PASS becomes ERROR `left_state_behind`, and a FAIL or ERROR keeps its result. Either way `left_state_behind` in the report, and the terminal under the scenario, show each invariant that failed, with its expected and actual values.
- Every later scenario carries `dirty_since: <id>` (`[environment dirty since <id>]` in the terminal) until the invariants hold again, so its failure can be read as a likely consequence. A scenario that ran in a dirty environment isn't blamed for it. When they don't hold before the first scenario, the report's `dirty_at_start` shows them and the first scenarios carry `dirty_since: the start of the run`.
- An invariant that can't be checked, such as one that times out, is ERROR, and the environment's state is then unknown, not dirty. Before the first scenario that stops the run: every scenario is NOT_RUN `invariant_error` (exit 2), and `dirty_at_start` shows the invariant. After a scenario, a PASS becomes ERROR `invariant_error`, and `invariant_errors` shows every invariant that didn't pass. If none of them failed, the next scenario is judged as usual. If one failed while another errored, the run stays dirty, as when one fails on its own: later scenarios carry `dirty_since` naming this scenario, or, if the run was already dirty, still naming the scenario or the start of the run that made it so.

An invariant only observes: its driver must describe it as a read, and `save`, `as`, `on`, `variant`, `consistently`, `never`, `waive`, `unless_passed`, `wait`, `repeat`, `retry`, `expect_one_of`, `${run.id}`, saved values and `${row.…}` are refused (exit 3, INV-01). `eventually` lets it wait, for a container that takes a moment to go; once an invariant has failed, it is sampled once after each later scenario, without the wait, until it holds again, so one leak doesn't add a whole window to every scenario after it (feature `invariants.sample_once`). It never acts, so it can't hide what a scenario left. Its identity must be declared (INT-12), and its credentials are loaded whichever scenarios a run selects, so `--only` and `--rerun-failed` check it too. With `app_logs`, its requests aren't in any scenario's log window: Proctor waits `app_logs.flush_wait` before and after the invariants, so each check after a scenario or table row adds up to two waits, unless every invariant's driver reads only a system outside the application, as `docker` and `otel` do (feature `invariants.outside_application`): such a check can't write to the application's log, so it adds no wait. A specification set without `invariants` checks none. `proctor diff` lists a removed invariant (`invariant_removed`) and a changed one (`invariant_changed`) as weakenings, and an added one with the other changes.

## Fixtures

Data every scenario uses, such as an organization, a user and that user's access token, can be prepared by Proctor itself, once per environment instance, instead of by a script that runs after `up` and outside every check. Declare the steps under `fixtures` in `proctor.yaml`:

```yaml
# proctor/proctor.yaml
identities:
  anonymous: { type: none }
  admin: { type: bearer, minted: true }
secrets: [admin_password]
fixtures:
  steps:
    - id: sign-in
      do: http.request
      identity: anonymous
      with: { method: POST, path: /api/sessions, body: { email: admin@example.test, password: "${secret.admin_password}" } }
      expect: { equal: { $.status: 201, $.body.token_type: Bearer } }
      save:
        admin_token: { from: $.body.access_token, secret: true, credential_for: admin }
    - id: org
      do: http.request
      identity: admin
      with: { method: POST, path: /api/orgs, body: { name: "acme-${run.id}" } }
      expect: { equal: { $.status: 201 }, present: [$.body.id] }
      save: { org_id: $.body.id }
  refresh: { before_expiry: 2m }
```

```yaml
- id: read-org
  do: http.request
  identity: admin
  with: { method: GET, path: "/api/orgs/${fixture.org_id}" }
  expect: { equal: { $.status: 200, $.body.id: "${fixture.org_id}" } }
```

- **When.** Each instance runs the fixture steps once, in order, after its readiness check, the drivers' proofs and `identity_check`, and before the environment invariants' first check and the first scenario; an authoritative run runs them once on the environment it checks. A step runs as a scenario's setup step does, with its expectations, saves, `wait`, `repeat` and time checks. A fixture has a `${run.id}` of its own, unique to the run ([The run id](../reference/specifications.md#the-run-id)). With `app_logs`, a fixture's log lines are in no scenario's window: Proctor waits `app_logs.flush_wait` after the fixtures.
- **Values.** Each value a fixture step saves is `${fixture.<name>}` in every later fixture step, and in every scenario, table and invariant the instance runs: their steps, setup, cleanup and teardown, `with` and `expect`. A fixture step can't use a value a scenario saves (`${<name>}`), `${row...}` or a value only a later fixture step saves (exit 3, FIX-09), and `${fixture.<name>}` must name a value a fixture step saves (FIX-09). A `secret: true` save stays hidden, `[redacted]`, in the terminal, the report and transcripts, as any [secret save](../reference/specifications.md#saving-part-of-a-value) does, and can't be in `expect_logs` (EXE-10); a transcript shows any other fixture value as `${fixture.<name>}`, and text built from a fixture's `${run.id}` as `${run.id}`, so it reads the same in every run. A fixture value is shared by every scenario of the instance, so it doesn't count as a saved value for FIX-05 and EXE-09: a scenario still builds what it writes from `${run.id}`, and a destructive act on a target built from a fixture value needs its guard, since it would take away what later scenarios use.
- **Credentials.** A [minted identity](../reference/specifications.md#credentials-a-step-obtains) whose credential a fixture step saves with `secret: true` and `credential_for` is sent by every later fixture step and by every scenario, table setup and teardown, and invariant of the instance that uses it; the report's `action.credential_from` is `fixture.<name>`. Each minted identity has one source: a scenario that saves `credential_for` an identity a fixture feeds, a fixture step that uses a minted identity before an earlier fixture step saves its credential, and a credential saved without `secret: true` are refused (exit 3, AUTH-08).
- **Rules.** A fixture step is a setup step, and the checks of setup apply: no `variant`, EXE-07 waiver, `unless_passed`, `retry` or `expect_one_of`; a read-only check such as `docker` or `redis` is refused (FIX-03); its operation, with its outcome, must be one a verification step of the set exercises, unless it computes (FIX-08); and EXE-09 and FIX-05 hold among the fixture steps. A fixture can't open or use a handle (`as`, `on`), and an empty `steps` is refused (exit 3, FIX-09). The name `fixture` is reserved for identities (INT-12).
- **Failure.** A fixture step that doesn't pass is ERROR `fixture_failed`, the later fixture steps are NOT_RUN, and every scenario of the instance is NOT_RUN `fixture_failed`, with a message naming the step (exit 2); other instances run on. The terminal's `Fixtures:` line gives each instance's result, and the steps of a fixture that failed are shown below it; the report's `fixtures` has each instance's run ([Fixtures in the report](../reference/reports.md#fixtures)). `proctor diff` lists a removed fixture step as the weakening `fixture_removed`, and a changed or added one, and a changed `refresh`, with the other changes (feature `fixtures`).

### Refreshing a credential before it expires

A credential a fixture obtains often expires sooner than the run ends. With `refresh` (feature `fixtures.refresh`), before each scenario and each table row, Proctor reads the `exp` of each credential a fixture step saved that is a JWT (three base64url parts, the middle one a JSON object with a numeric `exp`). When one expires within `before_expiry` (default `2m`, from `1s` to `24h`), Proctor runs again the fixture step that saved it, and the credential it saves, with every other value that step saves, replaces the old one for every later step. A refresh never interrupts a step or a scenario, so give `before_expiry` more time than the longest scenario or table row takes. Only that step runs again, so obtain the credential in a fixture step of its own that can be sent twice, such as a sign-in after the step that creates the user. A credential that isn't a JWT with `exp`, such as an API key, is never refreshed. Each instance refreshes its own credentials.

A refresh step that doesn't pass, or that saves a credential that has already expired, is ERROR `fixture_refresh_failed`, and the scenario or table row it ran before and every later one on that instance are NOT_RUN `fixture_refresh_failed` (exit 2); a table whose setup ran still runs its teardown. Between a table's rows, the refresh is outside the table's app-log window. The report's `fixtures[].refreshes` lists each refresh with the scenario it ran before, its identities and its steps, and `fixtures[].credentials` gives each credential's `expires_at`. `refresh` without a fixture step that saves a credential (`credential_for`), and a `before_expiry` that isn't a duration from `1s` to `24h`, are refused (exit 3, FIX-10).

## Application logs

With `app_logs` in `proctor.yaml` and `app_logs: { file: <absolute path> }` in the binding, any line at a failing level (ERROR, FATAL or PANIC by default) that the application writes to that file during a scenario fails it, unless the scenario lists it under `expect_logs` (EXE-10). Lines are JSON objects by default; `format: logfmt` reads `key=value` lines as Go's `slog.TextHandler` writes them, and `level_numbers: { 30: INFO, 50: ERROR, 60: FATAL }` maps numeric levels such as pino's; map every number the application writes, since an unmapped one is ERROR (`app_logs_unmapped_level`). A log line that doesn't read under the declared format is ERROR (`app_logs_unparsed`), never a pass, except a panic's stack trace, and so is a scenario none of whose lines reads, which usually means `format` or `level_field` is wrong. A last line at a failing level counts even before its line break is written, once, in the scenario it was written in.

`unparsed: allow` skips such lines instead, for a log that also holds lines in another format, such as a runtime's or an emulator's. The scenario is judged by the lines that read, and one none of whose lines reads isn't an error by itself (feature `app_logs.allow_none_parsed`). Nothing in that window was checked, though: an `expect_logs` entry still fails as not seen, with a message saying that no line read, and the report's `app_logs` has `lines_parsed: 0` and the first skipped line under `first_unparsed`, so a wrong `format` or `level_field` shows there. Every line is still scanned for credentials and secrets, read or not. `proctor diff` reports adding `unparsed: allow` as a weakening.

Each `expect_logs` entry names a line the scenario is expected to write; one not seen fails the scenario, or is `NOT_RUN` when a setup or verification step of the scenario, or of the table, didn't run, since that step may be what writes it (feature `app_logs.unran_not_judged`); a line matches it when both its level and its message do. An entry at a failing level also allows such lines, which would otherwise fail the scenario; an entry at any other level, such as `INFO`, only checks that the application writes the line, such as `another run holds the lock` when a second job starts while one runs, and allows nothing (feature `app_logs.expect_any_level`):

- `level` (required): compared with the line's level ignoring case: one of `app_logs.levels`, or any other level the application writes, such as `INFO` or `DEBUG`, or a name `level_numbers` maps a number to.
- `message` (required): text, compared with the whole value of the line's message field (`message_field`, default `msg`) exactly, byte for byte, with its case and spaces: not a pattern or a part of the text. A message field that isn't text reads as its JSON text, an object with its keys sorted, as the report's `unexpected` shows it. To match an object by some of its keys instead, such as an error record `{"level":"ERROR","message":{"errorType":"Error","errorMessage":"boom","stackTrace":[…]}}`, give `message` as a mapping: a line matches when its message field is an object holding each listed key with an equal value (numbers by value, a nested object or list whole), whatever other keys it has (feature `app_logs.message_object`). An empty mapping, or a mapping with `format: logfmt`, whose messages are text, is refused (exit 3, EXE-10).
- `count` (optional, at least 1): without it, the entry needs at least one such line; with it, exactly that many.

```yaml
expect_logs:
  - level: ERROR
    message: payment declined
  - level: ERROR
    message: { errorType: Error, errorMessage: boom }
    count: 1
  - level: INFO
    message: another run holds the lock
```

A line that matches several entries counts for each, and two entries with the same level, ignoring case, and the same message are refused (exit 3, EXE-10).

A `message`, its text or a mapping's keys and values, can hold references, replaced when the scenario's steps and cleanup are done, before its log is checked: `${run.id}`, `${instance.…}`, `${time.…}`, `${<identity>.<key>}` and values its steps saved, so an entry can match the line about the request a step sent, such as `message: "order ${order_id} failed"` (feature `app_logs.message_references`). A whole reference keeps its value's type, as in `with`, so `{ orderId: "${order_id}" }` matches a saved number as a number, and `$${` is a literal `${`. A table's `expect_logs` is checked once for all its rows, so it can use only what the table's setup saves, and no `${row.…}` (TBL-05). `${secret.…}` (AUTH-07), `${fill(N)}` and `${hmac.sha256(...)}` (EXE-02) and a value saved with `secret: true` (EXE-10) are refused (exit 3), since a line that holds a secret fails the scenario anyway. An entry whose value wasn't saved, because its step didn't pass or didn't run, fails, naming the value. The report's `expected[].message` is the message as compared.

The application's log must never hold a credential or secret Proctor knows: an identity's or variant's credential, a declared secret, a binding `*_env` value or a value a `secret: true` save captured, whether or not its step passed, of 8 characters or more; an identity's `values` aren't secret. A line in a scenario's window that holds one fails the scenario with reason `secret_in_app_log`, naming what it holds but never the value; a secret the line holds escaped, such as a quote written `\"` or a letter written `\u00e9` in JSON or logfmt, also inside JSON logged as text, counts too. A value of several lines counts when the log holds all its lines one after the other, whatever stands before the first and after the last, in any [form Proctor hides](../security-model.md#what-proctor-enforces). After the last scenario, Proctor reads the whole log once more, so a line written outside every scenario's window, such as at start-up or during an identity or invariant check, fails the run (exit 1) under the report's `app_log_secrets` (feature `app_logs.secrets`). When it can't read the file then, the run is an ERROR (exit 2), whatever the scenarios gave. A file replaced or truncated during the run is read only as it is then, and a receiver that was restarted or refused log records gives only those it holds, which the report notes. With several instances, once the last one has ended, Proctor looks in each one's log again for what the others learned is a secret since, so its `down` may delete the file or stop the receiver, but not truncate the file, or that second search is left out, which the report notes.

An application that exports its logs over OTLP is checked the same way with `app_logs: { otel: <endpoint> }` in the binding, the address of the `proctor-sim otel` receiver it exports to (see [Telemetry](../reference/drivers/telemetry.md)), instead of `file`; give exactly one of the two (exit 3). The window is the receiver's log records from the scenario's start to its end, whoever sent them, so an undeclared ERROR from any service fails the scenario. A record's level is its `severity`, its message the body (a map body is an object message), and it reads as one JSON line, `{"time","level","msg","service","trace_id","span_id",<attributes>}`, with an attribute whose name clashes with one of those under `attributes`; `expect_logs`, approved logs and redaction work as with a file. A record without a severity is ERROR `app_logs_unparsed` unless `unparsed: allow`, and `format`, `level_field`, `message_field` and `level_numbers` can't be set with `otel` (exit 3). A receiver that refuses log records during a scenario because it's full, refuses a whole log export (OTLP/gRPC, an encoding or data it can't read, a request that is too large), or restarts, makes the scenario ERROR `app_logs_unreadable`. The search for credentials and secrets reads the whole record, also what that line leaves out, such as its resource, its scope and its event name, and what a base64 text decodes to (feature `app_logs.whole_record`).

Before reading the window, a scenario waits `app_logs.flush_wait` for the application's last lines: `300ms` by default with a file, `1500ms` with `otel` (exporters send logs in batches), at most `10s`.

## UUIDs the application requires

`${run.id}` keeps what a scenario writes apart from what earlier runs left, but an application that takes only a UUID, such as a worker whose events carry a UUID id, can't be given one built from it, and a fixed UUID matches what the last run against the same environment stored: a worker that ignores an event id it has seen (`ON CONFLICT DO NOTHING`) would then pass without storing anything. Write `${uuid.<label>}` instead: a random UUID, made once for the scenario, that every step naming the same label sends or expects (feature `references.uuid`):

```yaml
- id: event
  do: bus.produce
  with:
    topic: users.events
    key: "${uuid.event}"
    value: { id: "${uuid.event}", type: user.created, data: { name: "Ada ${run.id}" } }
  expect: { at_least: { $.offset: 0 } }
- id: stored
  do: db.query
  with: { connection: app, query: "select name from users where event_id = $1", args: ["${uuid.event}"] }
  eventually: { within: 10s, every: 200ms }
  expect: { equal: { $.row_count: 1, "$.rows[0].name": "Ada ${run.id}" } }
```

Each run sends a new id, and FIX-05 counts a value that holds `${uuid.event}` as the run's own, as it does `${run.id}`. A [repeated step](#pacing-and-repeating-a-step) sends the same id each time, so `repeat: { times: 2 }` on `event` checks that a worker stores an event delivered twice once. A table's rows each get their own value of a label, unless the table's `setup`, `teardown` or `expect_logs` uses it. [UUIDs](../reference/specifications.md#uuids) has the rules.

## Dates and times

Retention windows, "the last N days", expiry and freshness depend on the date. Write such data relative to the scenario's start with [time references](../reference/specifications.md#times), not dates fixed when the environment starts, so a run that crosses midnight still agrees with itself:

```yaml
- id: seed
  do: http.request
  identity: anonymous
  with:
    method: POST
    path: /v1/samples
    body: { component: "api-${run.id}", day: "${time.today-89d}", at: "${time.now-30s:epoch_ms}" }
  expect: { equal: { $.status: 201, $.body.component: "api-${run.id}" } }
- id: window
  do: http.request
  identity: anonymous
  with: { method: GET, path: "/v1/samples/api-${run.id}/window" }
  expect: { equal: { $.status: 200, $.body.first_day: "${time.today-89d}" } }
```

Every step of a scenario sees the same instant, so the read expects the day the seed wrote. The report's `time_now` says which instant a scenario used, and transcripts hold the references, not the dates.

Proctor doesn't change the application's clock, so a scenario waits for time to pass in real time, which `eventually` bounds. A page in the browser driver is the exception: it can run on a [fake clock](../reference/drivers/browser.md#fake-clock) that a step moves forward, and a program on Linux can run on one the environment gives it, below. To check behaviour that takes minutes or hours, such as a staleness threshold or a schedule, give the environment shorter settings for it, such as a 2 s probe interval instead of 60 s, and assert on what those settings make happen. Leave a margin for the run's own duration: a value of `${time.now-30s}` is 30 seconds old when the scenario starts and older at its last step.

### A fake clock for the application

[libfaketime](https://github.com/wolfcw/libfaketime) gives a dynamically linked Linux program another time, such as 40 days later for an expiry, without changing the machine's: preloaded into the program, it answers the C library's time calls from `FAKETIME`. Install it in the image under test (`apt-get install faketime` on Debian, `apk add libfaketime` on Alpine) and set, for the program only:

| Variable | Value |
|---|---|
| `LD_PRELOAD` | the library: `/usr/lib/x86_64-linux-gnu/faketime/libfaketime.so.1` or `/usr/lib/aarch64-linux-gnu/faketime/libfaketime.so.1` on Debian, `/usr/lib/faketime/libfaketime.so.1` on Alpine |
| `FAKETIME` | `+40d` or `-2h` to shift the real time, which keeps running; `@2026-12-20 09:00:00` to start at that time and run on from it |
| `FAKETIME_DONT_FAKE_MONOTONIC` | `1`, so timeouts and sleeps, which use the monotonic clock, keep real time |

- **A run of a command.** A [cli](../reference/drivers/programs.md#cli-checks) command that starts a job lists `FAKETIME` in `step_env`, so each step gives its own time, `with: { command: invoices, env: { FAKETIME: "+40d" } }`, and sets the library in `fixed_env`, since `step_env` can't list a variable starting with `LD_` (CLI-01). A command that runs the job in a container passes both on, such as `docker compose run -e LD_PRELOAD -e FAKETIME -e FAKETIME_DONT_FAKE_MONOTONIC job`.
- **A service that keeps running.** Give its container the three variables in Compose, with `FAKETIME_TIMESTAMP_FILE` naming a file in a folder the environment mounts and `FAKETIME_NO_CACHE=1` in place of `FAKETIME`; the service then reads its time from the file on every call, and a cli act that writes a new line to it, such as `+40d`, moves the service's clock during the scenario.
- **What it can't reach.** A statically linked program, a Go program (which reads the clock without the C library, even when linked dynamically), and a program the kernel won't preload into (setuid ones) keep real time; a Go service needs a clock setting of its own for tests. On macOS, `DYLD_INSERT_LIBRARIES` doesn't reach the system's protected programs, so run the application in a Linux container. Check that the program still waits as it should: with the libfaketime of Debian 12 and Alpine 3.22, Python's `time.sleep` (3.11 and 3.12) fails with `OSError: [Errno 22] Invalid argument`, while `select` timeouts and the shell's `sleep` work.
- **Certificates.** A faked time outside a certificate's validity fails every TLS handshake the program makes. A simulator's CA is valid from a minute before the simulator starts for 30 days ([HTTP simulator](../reference/drivers/fakes.md#http-simulator)), so keep a faked HTTPS client within that window, such as `+10d`, or give the simulator `--cert` and `--key` of your own with the dates the test needs.
- Proctor's `${time...}` references and the report's `time_now` keep the real time, so a step that writes a date for a faked application writes it relative to the faked time itself, such as `${time.today+40d}` for `FAKETIME=+40d`.
