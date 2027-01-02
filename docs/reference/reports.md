# Reports and exit codes

## Exit codes

Exit codes: 0 passed, 1 a scenario failed, 2 an infrastructure error, 3 invalid input, 4 integrity violation. When several apply, 4 wins over 3, 3 over 1, and 1 over 2. Every local `RESULT:` line, from `validate`, `run`, `mutate` and `discover`, ends `(exit <n>, local, non-authoritative)`, a run that stops before it sends anything included; a partial run's ends `(exit <n>, local, non-authoritative; <k> of <m> scenarios selected)` instead, `of 1 scenario` when the suite has one; a run with scenarios NOT_RUN `os_not_listed` adds `; <n> scenarios not run on <system> (os_not_listed)`, or `1 scenario` for one, before the closing parenthesis; and a [rehearsal](../guides/ci-github.md#rehearsing-a-run)'s `(exit <n>, rehearsal, non-authoritative)`.

On [an interrupt](cli.md#how-an-interrupt-ends-a-command), `run` starts no new scenario, marks the rest NOT_RUN `aborted`, writes its report with `aborted: true` and exits 2 (1 if a scenario already failed), whether the interrupt comes during `prepare`, `up`, the wait for readiness, a scenario or `down`; `mutate` likewise starts no new mutant, and `discover` no new batch of rows or shrinking run, and both still run `down`. A `git` that hasn't ended 10 seconds after the interrupt is stopped, so one that hangs can't keep a command from ending. A panic inside a scenario makes it ERROR `internal` and the run goes on; a panic anywhere else exits 2 with `reason: internal`, and the report is still written.

## Terminal output

When every scenario of a run is NOT_RUN for one reason, such as `environment_not_ready`, the terminal prints one `NOT_RUN  all <n> scenarios and their <m> steps  (<reason>)` line in their place, with the message they share, if any, under it, and the `RESULT` line ends `; every scenario NOT_RUN <reason>)`, or for a partial run `; <k> of <m> scenarios selected, every one NOT_RUN <reason>)`; the JSON report still lists every scenario and step (feature `report.not_run_once`). Each such scenario's progress line on stderr names its reason in place of its time (feature `progress.not_run_reason`).

The `Drivers:` list of `validate` and `run` gives an official driver as `<name> official <kind> <version>  sha256 <first 16 hex digits>`, with each name padded with spaces to the longest one, then one space, so the columns line up, as `db   official postgres 0.9.0  sha256 …` and `http official http 0.9.0  sha256 …` in a run with both; a driver `scripts/build.sh` built says `0.0.0-dev`, and its checksum tells which one it is; `unpinned` stands before `sha256` for one whose checksum `proctor` doesn't hold (INT-17). A repository driver's line names its program and where it runs ([Repository drivers](../guides/repository-drivers.md#in-authoritative-mode)). The JSON report's [`drivers`](#drivers) give the same facts as fields (feature `drivers.kind_always`). On a run on several instances, a driver whose line and proofs are the same on every instance is listed once, marked `(all instances)`.

A run's `Platform:` line names the system, the processor and how many CPUs the run could use, such as `Platform:        linux/arm64, 4 CPUs`, as `provenance.platform` does in the report, so two runs that disagree can be compared. Its `Target:` line names the binding's `environment`: `unnamed (the binding gives no environment)` without one, and `(not started)` when no instance of an [environment run](../guides/environments.md) got as far as reading its binding. Under a scenario's `app-logs` line, the terminal shows each unexpected log line, and `first_unparsed` and `first_unmapped`, cut at 240 bytes with `[cut at <n> of <m> bytes; the JSON report has the whole line]`, and shows a line once for each level and message, followed by `and <k> more unexpected lines with the same level and message`, such as a line a [repeated step](../guides/specifications.md#pacing-and-repeating-a-step) logs each time; the report's `app_logs.unexpected` keeps each line it lists whole.

## Results and reasons

Each scenario, table case and step is PASS, FAIL, ERROR or NOT_RUN. FAIL means the application didn't do what the specification says; ERROR means the check itself couldn't be completed, such as a timeout or a driver problem; NOT_RUN means nothing was sent. Anything but PASS carries a `reason`, and an ERROR often a `cause` too, such as `timeout`, `invalid_request` or `unsupported_result` ([Causes](#causes)). `proctor run --brief` lists them in one line each ([Brief run output](cli.md#brief-run-output)).

| Reason | Means |
|---|---|
| `aborted` | An interrupt stopped the run: what hadn't started is NOT_RUN, and a step it cut short is ERROR with cause `interrupted`, its `duration_ms`, and a `message` that says how long the step had run, such as `the run was interrupted 1.2s into the step, after 6 whole samples; the last whole sample is shown`. A step that samples (`eventually`, `consistently`, `never`, `retry`) counts only its whole samples, in the message and in `samples` alike, so a sample whose call the interrupt cut short isn't one; that call's driver error follows as its own clause, such as `; the driver was stopped because call was cancelled`, and a step interrupted before its first sample finished says `after 0 whole samples` and shows none. A step that samples (`eventually`, `consistently`, `never`, `retry`) keeps the `assertions` of its last whole sample, as a failure does, so it shows what it was still waiting for |
| `app_logs` | The [app-log check](../guides/specifications.md#application-logs): FAIL for a line at a failing level that `expect_logs` doesn't list, ERROR when the log can't be read (cause `app_logs_unparsed`, `app_logs_unmapped_level` or `app_logs_unreadable`) |
| `cleanup_failed` | A cleanup step didn't pass, so a passing scenario became ERROR; a failing scenario stays FAIL |
| `cleanup_not_needed` | A cleanup step with `unless_passed` didn't run because the step it names passed; it doesn't count against the scenario |
| `cleanup_unguarded` | A guarded destructive cleanup act on a fixed target didn't run, because one of the steps that guard it failed or errored, or none of them ran; its message names them ([Cleanup](../guides/specifications.md#cleanup)) |
| `configuration_error` | The configuration or a specification is invalid (exit 3), so nothing ran |
| `down_failed` | The run's own `reason`, never a scenario's: every scenario that ran passed and nothing else went wrong, but a `down` script failed (exit 2), so it may have left something behind |
| `driver_not_in_base` | Authoritative mode: the scenario uses a repository driver the base commit doesn't have (exit 2) |
| `driver_stopped` | A driver the scenario uses was stopped earlier in the run, after it didn't answer in time or crashed, and couldn't be [started again](../guides/specifications.md#step-timeouts), so nothing was sent; the steps' `message` names where it stopped |
| `earlier_step_failed`, `earlier_step_errored` | An earlier step failed or errored, so this step wasn't sent |
| `environment_not_ready` | A target didn't report ready within `--ready-timeout`, so no scenario ran (exit 2); the scenario's message says what the wait last saw, as the report's `readiness` does |
| `fixture_failed` | A [fixture](../guides/specifications.md#fixtures) step didn't pass, so no scenario of its instance ran (exit 2); the scenario's message names the step, and `fixtures` in the report shows it |
| `fixture_refresh_failed` | The fixture step run again to [refresh a credential](../guides/specifications.md#refreshing-a-credential-before-it-expires) didn't pass, or saved one that had already expired, so this scenario and every later one on its instance didn't run (exit 2) |
| `handle_close_failed` | A handle the scenario opened, such as a connection or a process a step started, failed to close at the end of the scenario, or couldn't be closed because its driver had stopped (`gone`), so what it holds may still be open or running: a passing scenario became ERROR, its steps keep their results, its `message` names each such handle with its driver and the step that opened it, and the scenario's `handles` says why; a failing scenario stays FAIL. In a table, the row counts as one that didn't pass for the later rows' cleanup and the teardown ([Handles](driver-protocol.md#handles)) |
| `handle_not_open` | The handle the step names with `on` isn't open, because the step that opens it failed or didn't run |
| `identity_check_failed` | The [identity check](configuration.md) failed, so no scenario ran (exit 3, or 2 when a request errored) |
| `instance_not_started` | The scenario's [instance](../guides/parallel-instances.md) didn't start, because its `up` script failed, its binding couldn't be used, its drivers couldn't start or `prepare` failed; its message names the instance, and why is given once, in the instance's `problem`. A queued file that no instance took, because none started, is reported under instance 1 with a message saying no instance started. When `prepare` failed, every scenario has the same message, and why is given once, in `instances.prepare_problem` |
| `internal` | A panic inside Proctor; a scenario it hits is ERROR and the run goes on |
| `invariant_error` | An environment invariant couldn't be checked, so whether the environment is clean is unknown: before the first scenario no scenario runs (exit 2); after a scenario a PASS becomes ERROR |
| `left_state_behind` | An [environment invariant](../guides/specifications.md#environment-invariants) didn't hold after the scenario, which had started clean; a PASS becomes ERROR |
| `log_not_approved`, `log_changed` | FAIL: the scenario has no approved log yet, or its log differs from the approved one (see [Approved logs](../guides/approvals.md#approved-logs)) |
| `log_too_large`, `log_not_written`, `log_unusable` | ERROR: the log is over `max_bytes`, the received file couldn't be written, or the approved file couldn't be compared |
| `missing_saved_value` | The step uses a value an earlier step didn't save, because that step failed or didn't run |
| `not_started` | The scenario never started; also an integrity violation (exit 4, INT-03) |
| `os_not_listed` | The scenario's or table's [`os`](../guides/specifications.md#scenarios-for-one-system) doesn't list the system the run is on, so nothing was sent, and a driver only such scenarios use wasn't started; its message says `runs only on linux (os); this run is on darwin`. A local run whose only other results are passes exits 0 as `partial`; an authoritative run exits 2, and `proctor report verdict` refuses the report |
| `secret_in_telemetry` | FAIL: telemetry holds a credential or secret Proctor knows (see [Telemetry](drivers/telemetry.md)) |
| `secret_in_app_log` | FAIL: a line of the application's log in the scenario's window holds a credential or secret Proctor knows (see [Application logs](../guides/specifications.md#application-logs)) |
| `secret_in_storage` | FAIL: a `browser.storage` read finds a credential or secret Proctor knows in the page's local or session storage (see [Storage and cookies](drivers/browser.md#storage-and-cookies)) |
| `secret_sent_to_fake` | FAIL: what the application sent to a fake service, as a fake's `received` step read it, holds a credential or secret Proctor knows (see [Secrets sent to a fake](drivers/fakes.md#secrets-sent-to-a-fake)) |
| `setup_failed` | A setup step didn't pass, so the scenario's steps didn't run: the scenario is ERROR, the setup step ERROR and each step NOT_RUN with this reason, while its cleanup still runs. When a table's setup doesn't pass, its rows are NOT_RUN and the table is ERROR, each with this reason |
| `transcript_not_approved`, `transcript_changed` | FAIL: the scenario has no approved transcript yet, or its transcript differs from the approved one (see [Approved transcripts](../guides/approvals.md#approved-transcripts)) |
| `transcript_too_large`, `transcript_not_written`, `transcript_unusable` | ERROR: the transcript is over `max_bytes`, the received file couldn't be written, or the approved file couldn't be compared |
| `unfinished` | The run's own `reason`, never a scenario's: the report was written when the last scenario had ended, and the run was stopped before it could replace it (below) |
| `trust_violation` | A driver's proof failed, such as the read-only check of a database role (DB-04) or a Redis user (REDIS-05), so no scenario ran (exit 4). The terminal prints each failed proof once, as an `INTEGRITY` line naming the driver and the proof, not also under the driver in `Drivers:`; the report keeps it in `violations` and `drivers[].proofs` (feature `run.proof_once`) |

A run killed in the middle leaves no report of its own, or this one:

- `run --report FILE` writes `FILE` once the last scenario has ended, before the `down` scripts have, with `result` `error`, exit code 2, `reason` `unfinished` and an entry in `errors`, and replaces it when the run ends. If the run is killed in between, that report stays: its scenarios' results are real, so `report show` and `run --rerun-failed` read it, and `report verdict` rejects it.
- A kill while a scenario runs, or of `mutate` or `discover` before the end, loses the results so far, and a report an earlier run wrote to `FILE` stays. Give each run its own `FILE`, or delete the old one first. An interrupt isn't a kill: the run then stops, runs `down` and writes its report.

## Causes

A step's, a scenario's or the app-log check's `cause` says what kept a check from completing, or, on a FAIL step, that the application's answer didn't meet its expectations. A driver gives one of the first nine in an error ([Driver protocol](driver-protocol.md)); Proctor gives the rest.

| Cause | Means |
|---|---|
| `unreachable` | The driver couldn't reach the target, such as a refused connection or a name that doesn't resolve |
| `timeout` | The target or the driver didn't answer before the step's deadline ([Step timeouts](../guides/specifications.md#step-timeouts)) |
| `unreadable_response` | The target answered with something the driver couldn't read |
| `response_too_large` | The answer was larger than the driver or the protocol takes; read less, such as with a narrower query |
| `invalid_request` | The driver or Proctor refused the step's request, such as an argument its policy doesn't allow, a value out of range or a file it may not read; the message says which |
| `query_error` | The target refused or failed the request, such as an SQL error or a failed `docker cp` |
| `unsupported_result` | The target answered with a value the driver can't turn into a fact, such as a column type it doesn't know |
| `driver_failed` | The driver failed: it crashed, broke the protocol, didn't answer within a second after the deadline, failed in a way it couldn't name, or gave a cause not in this table |
| `not_configured` | The driver got a call it can't serve as configured: before `configure`, or configured for validation only |
| `unexpected_response` | FAIL: the step's expectations didn't hold, or a fixture's saved credential expired before it could be sent; its assertions or message say which |
| `interrupted` | An interrupt cut the step or scenario short; its reason is `aborted`, or `setup_failed` for a setup step |
| `internal` | A panic inside Proctor stopped the scenario; its reason is `internal` |
| `app_logs_unparsed` | The app-log check: a log line doesn't read under the declared format, or none of the scenario's lines does ([Application logs](../guides/specifications.md#application-logs)) |
| `app_logs_unmapped_level` | The app-log check: a line's numeric level isn't in `level_numbers` |
| `app_logs_unreadable` | The app-log check: the log file or the receiver couldn't be read, or the receiver refused or lost records during the scenario |

## Passes that relied on sampling

A PASS is a PASS, but some needed more than one look. The report's `summary.passes_with_help` lists each setup or verification step of a passing scenario or table case that passed only this way, with `id` (a table case as `<table>/<case>`), `step`, `reason` and `samples`, and the terminal prints one line under `RESULT` that counts the scenarios with the first two reasons below and puts each in one group: an `eventually` step passed on a later sample, a `consistently` or `never` step passed on samples (TIME-05), or `both`, so the groups add up to the count (feature `report.passes_with_help`). The line names the first five scenarios and counts the rest, as `and 7 more`, and ends by pointing at `summary.passes_with_help`, which lists each step:

```text
RESULT: FAILED (exit 1, local, non-authoritative)
2 passes relied on sampling, each still a PASS: EV-001 (an eventually step passed on a later sample, not its first); CON-001 (a consistently or never step checked only its samples, TIME-05); the report's summary.passes_with_help lists each step
```

| Reason | Means |
|---|---|
| `eventually` | An `eventually` step passed on a later sample than its first: what it waits for wasn't so when the step began |
| `sampled` | A `consistently` or `never` step passed on samples, and a change between them, or after its window, can't be seen (TIME-05) |
| `late` | An `eventually` step whose passing sample was answered after its window: `window_ms` is the window, and `passed_after_ms` how long after the step began the answer came |
| `thinned` | A `consistently` or `never` step whose reads were too slow for its `every`, so it passed on `samples` of the `samples_due` it asks for |

`late` and `thinned` each have a line of their own, with the first five steps, since a slow machine makes them and they say how little the pass rests on (feature `report.weak_passes`):

```text
1 pass came after its window: EV-002 read (after 3.01s of within 1s)
1 pass took fewer samples than its step asks for, because reads were slow: CON-002 read (3 of 31 samples)
```

Neither changes the result. A sample counts by when it was due, not by when its answer came, and there is no smallest number of samples: a limit would fail a run for the machine's speed, which says nothing about the application. If the window matters, make the read faster, or give `within` or `every` the time the read takes on the slowest machine that runs the suite.

It is information only: the result stays PASS, because each such wait is written in the specification, where `proctor diff` lists a change to it (`time_check_changed`, `wait_longer`, `window_shorter`, `sampling_sparser`). A scenario placed on every instance is listed once. Cleanup and teardown steps, whose `eventually` and `retry` wait for the environment rather than check the application, and invariants aren't listed. A driver Proctor [started again](../guides/specifications.md#step-timeouts) isn't a reason: it starts again only before a scenario, so no passing scenario ran across a restart, and `drivers[].restarts` names each one. The field is left out when no pass relied on sampling; the authoritative job summary has the same line, which points at the report's field.

## Reports

Each command that takes `--json` prints exactly one JSON document on stdout, whatever the outcome, a refusal included, and `run`, `mutate`, `discover` and `prove` with `--report` write it to that file:

- `run --json` and a local `run --report` write [the run report](#the-run-report); `run --authoritative` writes [the authoritative report](#the-authoritative-report), and so does a [rehearsal](../guides/ci-github.md#rehearsing-a-run).
- `validate --json` writes [the validate report](#the-validate-report).
- `diff --json` writes [the diff report](#the-diff-report).
- `mutate --json` and `mutate --report` write [the mutate report](#the-mutate-report).
- `discover --json` and `discover --report` write [the discover report](#the-discover-report).
- `prove --json` and `prove --report` write [the prove report](#the-prove-report).
- `env up --json`, `env down --json`, `env status --json` and `env clean --json` write [the env report](#the-env-report).
- `drivers pin --json`, `report show --json` and `version --json` write [the other reports](#the-other-reports).

Every document has `result`, the outcome's name, and `exit_code`, the [exit code](#exit-codes): `passed` (0), `failed` (1), `error` (2), `invalid` (3) or `integrity_violation` (4), unless a report's own table names other values.

### Errors

A command whose output can't be written, such as to a full disk or a closed pipe, says so on stderr and exits 2, or with its own exit code when that is worse, so a failed run still exits 1. A command that refuses, or stops on an error, writes its messages on stderr, and with `--json` also lists them in the document's `errors`; a local `run`, `mutate`, `discover` or `prove` whose `--report` can't be written at the end prints its terminal output with an `ERROR` line for it and a `RESULT` line for the exit it ends with. `errors` is a list of text: each message without the `proctor <command>:` that starts its line on stderr. A message that reports a rule's finding starts with the rule's ID, such as `INT-08: commit "nope" isn't in this repository; check the name, or fetch the commit`; one that only names the rule it follows ends with it, such as `(ENV-06)`.

A command refused before it starts, for a flag it doesn't know or whose value it can't take, an argument it doesn't take, or a nearest `proctor/proctor.yaml` it can't look for ([Commands and flags](cli.md#commands-and-flags)), writes the same document as a command that refuses once started: `run`, `mutate`, `discover` and `prove` what a refused `run` writes, in `--report` too, with or without `--json`, by the rules of [`--report`](cli.md#commands-and-flags), an `env` command the env report, `drivers pin` the pin report, and `validate`, `diff`, `report show` and `version` only `result`, `exit_code` and `errors`.

In the tables below, a field is always there unless its "When" column says otherwise, and a list that is always there is `[]` when it holds nothing, never `null`; any other field Proctor has nothing for may be empty, `null` or left out. A table case is listed among the scenarios with its `table`, and named `<table>/<case>` in a list of IDs.

### The run report

Every local report, one that stops early included, has `trust` and `summary`.

- A `run` refused before it reads the configuration, for a flag or a `--report` path it can't use (exit 3), reports `result`, `exit_code`, `mode`, `errors`, `trust` and `summary`, with the authoritative report's fields in authoritative mode: on stdout with `--json`, and in `--report` by the rules of [`--report`](cli.md#commands-and-flags).
- A run stopped by an invalid configuration or specification (exit 3) reports every scenario and table case as NOT_RUN `configuration_error`, or only the selected ones when the drivers refused a run with `--only` or `--rerun-failed`, beside the validate report's `report`. A scenario or case left without a result is NOT_RUN `not_started` and an integrity violation (exit 4, INT-03).
- An ERROR the interrupt caused has cause `interrupted`; its reason is `aborted`, or `setup_failed` for a setup step.

| Field | Type | When | Meaning |
|---|---|---|---|
| `result` | text | | `passed`, `failed`, `error`, `invalid` or `integrity_violation`, as the [exit code](#exit-codes) says, or `partial` for a run with `--only` or `--rerun-failed` whose selected scenarios all passed ([Commands](cli.md#commands)), or for a local run whose only scenarios that didn't pass are NOT_RUN `os_not_listed` (exit 0) |
| `exit_code` | number | | the exit code |
| `mode` | text | | `local`; `authoritative` or `rehearsal` in [the authoritative report](#the-authoritative-report) |
| `aborted` | boolean | after an interrupt | `true` |
| `reason` | text | when there is one | `down_failed` or `unfinished`, or `internal` when a panic outside a scenario stopped the run ([Results and reasons](#results-and-reasons)) |
| `errors` | list of text | when the run stopped before its scenarios, such as on a flag, the binding or a driver that didn't start, its `--report` couldn't be written at the end, or the report is `unfinished` | why ([Errors](#errors)) |
| `trust` | object | | in local mode, `authoritative: false` and `reason`, which says that local mode reads the working tree, so the result is not evidence for a commit |
| `provenance` | object | unless the run stopped before its scenarios | [Provenance](#provenance) |
| `run_id` | text | with `provenance` | the run's ID, which the `Received:` folder's `manifest.json` repeats |
| `target` | text | with `provenance` | the binding's `environment`, as the `Target:` line names it ([Terminal output](#terminal-output)); on [instances](../guides/parallel-instances.md), every instance's |
| `readiness` | text | with `provenance` | `ready`, or `not ready: <message>` when a target didn't report ready within `--ready-timeout` |
| `violations` | list of text | | each integrity violation, as `<rule>: <message>` |
| `identity_check` | object | with `identity_check` in `proctor.yaml` | [Identity check](#identity-check) |
| `drivers` | list of objects | once the drivers started | [Drivers](#drivers) |
| `summary` | object | | [Summary](#summary) |
| `scenarios` | list of objects | | every scenario and table case: [Scenarios](#scenarios) |
| `tables` | list of objects | with tables | [Tables](#tables) |
| `received` | text | with an approved transcript or log to compare | the folder of the received files, printed as `Received:` ([Approved transcripts](../guides/approvals.md#approved-transcripts)) |
| `selection` | object | with `--only` or `--rerun-failed` | `only` (the IDs given), `rerun_failed` (the report given), `selected` and `total` (how many scenarios were selected, of how many) |
| `dirty_at_start` | list of [steps](#steps) | with [invariants](../guides/specifications.md#environment-invariants), when one didn't hold | the invariant steps that didn't pass before the first scenario, in a local or an authoritative report |
| `fixtures` | list of objects | with [fixtures](../guides/specifications.md#fixtures) | [Fixtures](#fixtures) |
| `app_log_secrets` | object | with `app_logs` in the binding | [Application logs](#application-logs) |
| `excludes_never_seen` | list of objects | on a run of every scenario that left none NOT_RUN, when there are any | each text or pattern that an `excludes` rules out and no answer of the run held, as `excludes`, with the `steps` that exclude it ([Matchers](specifications.md#matchers)) |
| `instances` | object | on [instances](../guides/parallel-instances.md) | [Instances](#instances) |
| `unsettled_proof_files` | number | in local mode, with `provenance` | how many [proof](proofs.md) files the manifest lists, none of whose proofs a run settles; `report verdict --mode local` names it in `ACCEPTED` when it isn't 0, and refuses a report without it (feature `report.unsettled_proofs`) |

#### Provenance

The commit fields let [`proctor report verdict --commit`](../guides/ci-github.md#the-verdict) tie a local report to a commit (feature `report.local_commit`). A local verdict refuses a report whose `worktree_dirty` isn't `false`, since what ran wasn't a commit alone.

`run` compares the working tree with the commit twice: before it starts anything, and again after the run's last scenario, before that instance's `down`. `worktree_dirty` is `true` when either comparison finds a difference, or when HEAD names another commit the second time (feature `report.worktree_compared`). With `--reuse-instance` and in an interrupted run the second one runs too; with several instances it runs once, when the last one has finished its scenarios, so it also sees what an earlier instance's `down` left. A tree that already differed at the start isn't compared again. An edit undone before the second comparison isn't seen, so change nothing in the tree while a run is going, or check a fresh checkout in CI.

A comparison doesn't rest on `git status` alone, which Git can be told to keep quiet. Unless `git status` shows a staged change or a file that isn't tracked, Proctor also reads every tracked file and compares it with what a checkout of the commit writes, with the commit's own `.gitattributes` (line endings, `ident`, encodings) and none of the repository's local settings. So it is `true` for:

- a tracked file whose content, executable bit or symbolic link differs, or that isn't there, one whose folder a symbolic link replaced included, even under `git update-index --skip-worktree` or `--assume-unchanged`, in a sparse checkout, or behind a setting in `.git/config` or `.git/info/attributes`, such as `core.fileMode`, `core.symlinks`, `core.autocrlf`, `core.fsmonitor` or a filter;
- a staged change, even when the file itself is as the commit has it;
- a file that isn't tracked and that no `.gitignore` file in the tree ignores, even one `.git/info/exclude` or `core.excludesFile` lists;
- a `.gitignore` file that isn't in the commit, even one that ignores itself, since it can hide other added files. One in a folder that a committed `.gitignore` file ignores doesn't count: tools write one into their caches, such as `.venv/` or `.ruff_cache/`, so have a committed rule ignore the folder itself;
- a submodule checked out at another commit, whose own tree differs in one of these ways, or whose `core.worktree` names another folder. One that isn't checked out, its folder empty, doesn't count.

Git never lists a named pipe, a socket, an empty folder or what a nested `.git` folder holds, so a comparison doesn't see one that was added.

A Git LFS file passes as its pointer or as the content its pointer names. A file that another filter rewrites on checkout, such as git-crypt's, counts as changed, since Proctor runs no filter from the repository's settings. When a comparison fails, or Proctor can't read HEAD, `worktree_dirty` is `true` and `run` says why on stderr. A comparison never writes to the repository. Its time grows with the number and size of the tracked files, a few seconds for 90,000 files of 1 GB in all, and with the number of files in ignored folders, where it looks for `.gitignore` files: about a second for 100,000.

`run` says on stderr what differs, naming one file, when `git status` doesn't show it and when the tree or HEAD changed during the run. So a run whose own scripts, application or scenarios write a file into the checkout is refused by the verdict, unless a committed `.gitignore` file ignores that file: build output, a log, a cache such as `__pycache__/`, a lock file or a generated file that the run rewrites, also when `down` removes it or puts it back. Have a committed `.gitignore` file ignore what the run writes, or write it outside the repository, such as in `PROCTOR_INSTANCE_DIR`.

| Field | Type | When | Meaning |
|---|---|---|---|
| `proctor_version` | text | | the version of the `proctor` that ran |
| `config` | text | | the configuration's path |
| `sha256` | object | | the SHA-256 of each protected input read, by path |
| `commit` | text | left out in a repository with no commit yet, and when Proctor can't read HEAD, where `worktree_dirty` is `true` | the full ID of the commit checked out when the run started |
| `worktree_dirty` | boolean | | `true` when the working tree differed from `commit`, as above, when the run started or after its last scenario, when HEAD moved in between, or when either couldn't be read |
| `inputs` | object | | the time limits and variables the run was given: [Inputs](#inputs) |
| `platform` | object | | the machine Proctor ran on: `os`, `arch` and `cpus`, the CPUs it could use (feature `report.platform`) |

#### Inputs

`provenance.inputs`, in a local and an authoritative report, records what can change a run's result from outside the commit and isn't elsewhere in the report (feature `report.inputs`). It names each variable and says whether it was `set`, `empty` or `not_set`, never its value or a hash of it, since a value can be a secret and a report can be public.

| Field | Type | When | Meaning |
|---|---|---|---|
| `time_limits` | object | | each time limit that applied, as a duration such as `1m30s`, a default included, below |
| `environment_vars` | object | | each variable `--environment-var` passed to the environment's scripts, by name, with its state; `{}` in local mode, which doesn't take the flag |
| `proctor_environment` | object | | the variables of Proctor's own environment that the run could use, by name, with their state, below |
| `binding_variables` | list of objects | | each variable a binding names, such as a driver's `password_env`, an identity's `token_env` or a secret's `env`: `instance`, whose binding it is, `name`, or `binding_key` when the name isn't shown, below, `state` and `from`, `env_file` when `up` wrote it to `PROCTOR_ENV_FILE`, or `proctor` when it comes from Proctor's own environment; `[]` when no binding was read |

`time_limits` holds `ready_timeout`, `start_timeout`, `up_timeout` and `down_timeout`, the [flags](cli.md#commands-and-flags) of those names, without the last two in a run with `--reuse-instance`, which runs no script. Once the configuration was read it also holds `max_call` and `max_window`, from `time_limits` in `proctor.yaml`, and `call_timeout`, the limit of a call when neither its step nor its driver gives one: 10 s, or `max_call` when that is shorter. A step's own `timeout` is in its specification, whose hash is in `sha256`, and a limit nothing can set belongs to the release, `proctor_version`.

A binding can hold a value by mistake where a variable's name belongs. So the report, and the message that a variable isn't set, show that text only when it is the name of a variable that is set or is written like one: upper-case letters, digits and `_`, with no part between two `_` longer than 15 characters, or 10 with a digit in it. They never show text that contains a value of 4 characters or more that Proctor knows as sensitive: one a binding's variable holds, or one of a variable with a name such as `DB_PASSWORD` in Proctor's environment, `--environment-var` or `PROCTOR_ENV_FILE`. The report then gives `binding_key`, the place in the binding, such as `drivers.db.password_env`, instead of `name`, and the message names that place too.

`proctor_environment` holds:

- in an authoritative run or a rehearsal, the variables [the scripts get](../guides/ci-github.md#the-environment-from-the-base-commit) without asking, such as `PATH` and `DOCKER_HOST`, some of which the drivers get too; for the scripts, one of the same name in `environment_vars` wins. An authoritative run adds `GITHUB_API_URL`, the address it asks to check CODEOWNERS;
- in a local run, the same names. The scripts get every other variable of Proctor's environment too, which the report doesn't list, since it would describe the machine of whoever ran it: a result that depends on one needs `--environment-var` in an authoritative run or a rehearsal, whose report names it;
- with `--reuse-instance`, only those the drivers can get, since no script ran. The report doesn't show what `proctor env up` was given.

The report has no hash of `proctor-sim`, `proctor-spy` or another program the environment's scripts start: Proctor doesn't start them and can't see which file ran, so it records the scripts' hashes and the names of the variables passed to them. To pin a simulator, start it from an image by digest in a protected file, or have `up` check its SHA-256.

#### Summary

| Field | Type | When | Meaning |
|---|---|---|---|
| `scenarios`, `passed`, `failed`, `errors`, `not_run` | number | | the scenarios and table cases, and how many had each result |
| `assertions` | number | | the assertions of their steps |
| `plain_scenarios`, `table_cases` | object | | the same counts for scenarios outside tables and for table cases, each as `total`, `passed`, `failed`, `errors` and `not_run` |
| `steps` | object | | the same counts for their steps |
| `failed_ids`, `errored_ids` | list of text | | the scenarios and table cases that failed or errored |
| `integrity_violations` | list of text | | the report's `violations` |
| `passes_with_help` | list of objects | when a pass relied on sampling | [Passes that relied on sampling](#passes-that-relied-on-sampling) |
| `protected_changes` | number | authoritative mode | how many protected files the change touches |

A placed file's scenarios appear once per instance and count once in `summary`.

#### Drivers

| Field | Type | When | Meaning |
|---|---|---|---|
| `instance` | number | on instances | the instance it ran for |
| `name` | text | | its name in `proctor.yaml` |
| `official` | text | | the official driver it is, empty for a [repository driver](../guides/repository-drivers.md) |
| `command`, `image` | list of text, text | a repository driver whose `proctor.yaml` entry gives them, whether or not it ran in its image | its `command` and `image` |
| `platform` | text | a driver that ran in its image | the image's platform |
| `host_program` | text | a repository driver whose `command` ran on this machine | the absolute path of the program its `command` started, from `PATH` or its folder, so an authoritative report shows its runtime came from the CI machine, not a pinned image |
| `source_commit` | text | authoritative mode, a repository driver | the base commit its folder came from |
| `checkout_differs` | text | authoritative mode, a repository driver whose `command` ran on this machine, when the checkout wasn't the tested commit before the first scenario or after the last | the first difference found, or why the two couldn't be compared: such a driver can read the checkout, so its facts may come from files that aren't the tested commit's ([What a driver on this machine may read](../guides/repository-drivers.md#what-a-driver-on-this-machine-may-read)) |
| `version` | text | | the version its `hello` answered: for an official driver its release, or `0.0.0-dev` for one `scripts/build.sh` built |
| `origin` | text | | `official`, `unpinned` (an official driver whose checksum `proctor` doesn't hold), `command` (run on this machine) or `image` (run in its image) |
| `sha256` | text | an official driver | its program's SHA-256 |
| `start_ms` | number | | the milliseconds from starting the driver to its answer to `hello`, the slowest of the run's starts, which `--start-timeout` bounds |
| `proofs` | list of objects | when it proved anything | each proof's `name`, an identifier such as `read_only`, the same for each connection, `status` (`proven`, `unproven` or `failed`) and `detail`, which names the connection and the rule ([Messages](driver-protocol.md#messages)); `report verdict` rejects a report with one that isn't `proven` unless `--allow-unproven` names it ([The verdict](../guides/ci-github.md#the-verdict)) |
| `stderr`, `stderr_dropped_bytes` | text, number | when it wrote any | what it wrote on stderr, its last 64 KiB, and how many bytes of it weren't kept; for an official driver that didn't answer in time, also the programs it was running and its goroutine stacks ([Step timeouts](../guides/specifications.md#step-timeouts)) |
| `shutdown_problems` | list of text | when there are any | one entry each time Proctor stopped the driver and it didn't answer [`shutdown`](../guides/repository-drivers.md#writing-a-driver), didn't exit within 2 s, or 10 s for a driver in its image, and was killed, or exited with an error, and one entry for each further copy of an official driver, started to check a large suite's steps sooner, that failed, so the first one checked its steps; the text about a stop also ends `stderr` as a `proctor:` line, but the driver writes `stderr` too, so only this field is Proctor's own word |
| `restarts` | list of objects | when it was [started again](../guides/specifications.md#step-timeouts) | one per restart, below |
| `stopped_at_end` | text | when it stopped and no scenario ran after it, so it wasn't started again | where it stopped, in the form of a restart's `after` (feature `drivers.stopped_at_end`) |

A restart:

| Field | Type | When | Meaning |
|---|---|---|---|
| `after` | text | | where the driver stopped: `<scenario>/<step>` at a step, or `<scenario>/close <handle>` while Proctor closed a handle after the scenario's steps, `<handle>` being its `as` name or `(unnamed)` (feature `drivers.restart_at_close`), or `checking <specification>: scenario <id> steps[<n>]` when it didn't answer while the steps were checked |
| `before` | text | | the scenario, the table row as `<table>/<row>`, or `invariants after <scenario or row>`, it was started again before, or `checking it once more` |
| `at` | text | | when, in RFC 3339 |
| `result` | text | | `restarted` or `failed` |
| `message` | text | when there is one | what happened |

#### Scenarios

Each entry of `scenarios` is a scenario or a table case.

| Field | Type | When | Meaning |
|---|---|---|---|
| `instance` | number | on instances | the instance it ran on |
| `round` | number | with `run --repeat` | the round it ran in, from 1; `summary` counts a scenario once, with its worst round |
| `id`, `name` | text | | its `id` and `name` |
| `specification` | text | | the specification file's path |
| `table` | text | a table case | its table's `id` ([Tables](#tables)) |
| `result`, `reason`, `cause`, `message` | text | `reason` on anything but PASS; `cause` and `message` when there are any | its result, and why ([Results and reasons](#results-and-reasons)) |
| `steps` | list of objects | | its steps: [Steps](#steps) |
| `duration_ms` | number | | from the start of its first step to the end of the invariant check after it, with a table's last row also counting the table's wait for the application's last log lines; 0 when it didn't run. [Parallel instances](../guides/parallel-instances.md#run) are balanced by it |
| `time_now` | text | when one of its steps uses a [time reference](specifications.md#times) | the instant its time references stand for, RFC 3339 in UTC with milliseconds; a table's rows share their table's (feature `references.time`) |
| `first_failure` | text | when a step didn't pass | that step's `id` (feature `report.first_failure`) |
| `handles` | list of objects | when it opened a handle | each handle, below |
| `cleanup`, `cleanup_failure` | text | with [cleanup steps](../guides/specifications.md#cleanup) | `cleanup` is the worst result of the cleanup and teardown steps that were needed (`FAIL`, then `ERROR`, `NOT_RUN` and `PASS`), or `NOT_NEEDED` when each one was NOT_RUN `cleanup_not_needed`; `cleanup_failure` names the first of them that didn't pass |
| `app_logs` | object | with the [application-log check](../guides/specifications.md#application-logs) | [Application logs](#application-logs) |
| `transcript`, `approved_log` | object | with an [approved transcript or log](../guides/approvals.md) | [Approved transcripts and logs](#approved-transcripts-and-logs) |
| `left_state_behind` | list of [steps](#steps) | with [invariants](../guides/specifications.md#environment-invariants), when one failed after it | the invariant steps that failed after it |
| `invariant_errors` | list of [steps](#steps) | with invariants, when one errored after it | the invariant steps after it that didn't pass |
| `dirty_since` | text | with invariants, when the environment wasn't clean before it | the scenario since which it wasn't |

A handle the scenario opened ([Handles](driver-protocol.md#handles)):

| Field | Type | When | Meaning |
|---|---|---|---|
| `name` | text | when the step gave `as` | its `as` name |
| `driver`, `opened_by` | text | | its driver, and the step that opened it |
| `handle` | text | | the driver's ID for it |
| `close` | text | | `closed`, `failed`, or `gone` when its driver had stopped, so close wasn't sent |
| `message` | text | when it isn't `closed` | why |

#### Tables

| Field | Type | When | Meaning |
|---|---|---|---|
| `instance` | number | on instances | the instance it ran on |
| `round` | number | with `run --repeat` | the round it ran in, from 1; `summary` counts a scenario once, with its worst round |
| `id`, `name` | text | | its `id` and `name` |
| `specification` | text | | the specification file's path |
| `columns` | list of text | | its columns |
| `rows` | list of objects | | one per case: `case`, `cells`, `result`, and `reason` on a row whose own steps passed but which the table-wide `app_logs` check failed, such as `app_logs` (feature `tables.row_reason`) |
| `result`, `reason` | text | `reason` when there is one | the worst of its rows' results, or ERROR `setup_failed` when its setup didn't pass |
| `app_logs`, `approved_log` | object | as on a scenario | the table-wide [application-log check](#application-logs) and [approved log](#approved-transcripts-and-logs) |

#### Steps

A step is listed in a scenario's `steps`, a fixture's `steps`, `dirty_at_start`, `left_state_behind` and `invariant_errors`.

| Field | Type | When | Meaning |
|---|---|---|---|
| `id` | text | | its `id` |
| `case` | text | a table case's step | the case |
| `phase` | text | | `setup`, `verification`, `cleanup`, `teardown` for a [table's teardown](../guides/specifications.md#setup-cleanup-and-teardown), listed in the row it ran after, or `fixtures` |
| `result`, `reason`, `cause` | text | `reason` and `cause` when there are any | its result, and why ([Results and reasons](#results-and-reasons)) |
| `message` | text | when there is one | why it didn't pass, when the assertions alone don't say |
| `driver`, `origin` | text | once its driver is known | the driver it used, and the driver's `origin` ([Drivers](#drivers)) |
| `action` | object | once its driver is known | `driver`, `op`, `identity`, `variant`, `as`, `on`, `summary` (the driver's one line on what it did) and, on a step that sends a [minted identity](specifications.md#credentials-a-step-obtains)'s credential, `credential_from`, the name of the save it came from, never the value (feature `identities.minted`) |
| `evidence` | object | when the driver gave any | `request_excerpt` and `response_excerpt`, each scrubbed and cut at 4096 bytes, with `[cut at <n> of <m> bytes]` at the end, both counted with its secrets hidden, or `[cut at <n> bytes]` when the driver doesn't say how long the whole was, and `driver_duration_ms`, and with [`run --browser-screenshots`](drivers/browser.md#browser-screenshots), on a browser step on a page that failed or errored, `screenshot`, the PNG's path, or `screenshot_error`, why none was saved (feature `run.browser_screenshots`) |
| `duration_ms` | number | when it ran | how long it took, without `waited_ms` |
| `samples` | number | a sampled step | how many samples it took |
| `samples_skipped` | number | when above 0 | the due times a slow sample overran |
| `notice` | text | when there is one | such as a pass on samples (TIME-05), a pass on one sample after a skipped act, or a fixture step run again before a credential expires |
| `waited_ms` | number | a step with [`wait`](../guides/specifications.md#pacing-and-repeating-a-step) | the time it paused before it was sent (feature `step.wait`) |
| `repetitions` | list of objects | a step with `repeat` | one per repetition sent, in order, below (feature `step.repeat`) |
| `assertions` | list of objects | when it asserted anything | [Assertions](#assertions) |
| `saved` | list of text | when it saved values | the names it saved |
| `after_skipped_act` | boolean | when true | it ran after an earlier failure skipped one of the scenario's acts, so its result, a pass included, may come from the act that didn't run (feature `steps.after_skipped_act_any_result`) |

A repeated step's `message` names the repetition that didn't pass, and its `assertions` and `evidence` are that repetition's, or the last one's. A repetition:

| Field | Type | When | Meaning |
|---|---|---|---|
| `index` | number | | from 1 |
| `result`, `reason`, `cause`, `message` | text | `reason`, `cause` and `message` when there are any | its result, and why |
| `unjudged` | boolean | when true | `check: last` didn't judge it, so its `result` says only whether it was sent without an error |
| `summary` | text | | what the driver did |
| `duration_ms` | number | | how long it took |

#### Assertions

| Field | Type | When | Meaning |
|---|---|---|---|
| `kind` | text | | the matcher, such as `equal` or `contains`, or `secret_scan` (below) |
| `target` | text | | the path it checks |
| `at` | text | when `target` holds a [filter or negative index](specifications.md#paths) | the path it resolved to, such as `$.body.items[3].state` (feature `report.assertion_at`) |
| `claim` | number | one of several claims on one path | its index, shown as `claim[<n>]` ([Matchers](specifications.md#matchers)) |
| `expected`, `actual` | any | when there are any | what the specification expects, and what came back (for a failed `any` that claims values of the elements, the closest element, not the whole list, feature `report.any_closest_actual`); a value whose JSON is longer than 64 KiB holds the start of that JSON, as text |
| `expected_cut`, `actual_cut` | number | when `expected` or `actual` was too long for the report | the value's full length, of which `expected` or `actual` holds the first 64 KiB of JSON: for a text, whose kept JSON starts with `"`, its length in bytes; for a list or an object, starting with `[` or `{`, the length in bytes of its JSON (feature `report.values_cut`). The terminal, `run --brief` and `report show` show it as any long value: its start, then `… (N bytes)` for a text or `… (N bytes of JSON)`. When the terminal and `report show` cut a value they show, longer than 200 bytes, they say where the rest is: `the JSON report (--json or --report FILE) holds the whole value`, or `… keeps its first 64 KiB` when the report cut it too (feature `report.cut_value_pointer`) |
| `present` | boolean | | whether the path was in the fact |
| `result` | text | | `PASS` or `FAIL` |
| `message` | text | when it didn't pass | why |
| `note` | text | on an `absent` that passed beside a field with almost the same name | which field, so a mistyped path is seen ([Matchers](specifications.md#matchers), feature `report.assertion_note`) |
| `response` | text | a failed `equal` on an http step's `$.status` | the response's top-level `error` and `message`, or the start of the body ([http](drivers/apis.md#http)) |
| `cut_at` | number | when the value was cut | the bytes the driver kept |
| `overflow` | boolean | when the driver left records out of the list the claim reads, or cut one short | `true` |
| `secrets` | list of text | on one that didn't pass, when its `expected` or `actual` holds what Proctor shows as `[redacted]` | what it holds, such as `the secret saved as "code"` or `the credential of identity "alice"`, never the value, which the terminal adds as `it holds …, shown as [redacted]`; a `matches` pattern and a `contains` or `excludes` text are never hidden for their path's name, only the known credential and secret texts in them (feature `report.assertion_secrets`) |
| `redacted` | list of text | when it shows a value as `[redacted]` because of its path | why each such value is hidden, such as `$.body.password is hidden because its name holds "password"`, `… because redaction.json_paths lists $.body.pin` or `… because the operation's redact list names it`, at most 5 and a count of the rest, which the terminal adds after the assertion (feature `report.assertion_redacted`) |
| `differences` | list of text | below | where the value differs |

`differences` is given on a failed `equal` on a list, an object or a text that is long (80 bytes or more) or holds a line break, a failed `unordered`, a failed `matches` and a failed `any`, for its closest element (feature `report.claim_differences`). A failed `contains` on a text that long says which part of the expected text is there, where, and the line that holds it with the lines around it, or, when no 3 characters in a row are there, how the text ends (feature `report.nearest_text`). A failed claim on how a program ended, `$.exited`, `$.exit_code` or `$.signal`, first gets how its error output, its output or its screen ends, or that the output was cut and what the kept part ends with, and the message of any failed claim on a program that Proctor stopped for its time limit says so, and after how long (feature `report.program_ending`). A failed `equal` whose path holds a literal list index, such as `$.body.tools[3].name`, also gets a first line when the expected value sits at another index of that list, whether the path's value differs or isn't there: `$.body.tools[3].name: the expected value is at $.body.tools[4].name, another element of the list $.body.tools; if the step doesn't check the list's order, claim the element instead with any: { $.body.tools: { name: "search" } }`, naming up to three such places, and with the path after the index as the claim's key when it starts with a name (feature `report.equal_elsewhere`). It says where the value differs, at most 10 lines and a count of the rest, such as `$.ports[0]: expected "8000:8000", got "127.0.0.1:8000:8000"`, `$.files: missing "k" (expected element [10])` or `the pattern stops matching at line 5, column 12 (byte 56 of 93), after …, at …`, with each value cut at 100 bytes and hidden as `expected` and `actual` are. A place inside a hidden value, on either side, is moved to the value's start, so no part of it shows; a pattern that holds a hidden value, such as a saved secret, doesn't say where it stops, which would tell how much of the value the text holds; and an assertion whose path is hidden by its name or a redaction list has none. A pattern that starts with `.*` or `(?s).*` matches the start of any text, so its `differences` say instead where the rest of the pattern gets furthest, starting anywhere the `.*` reaches: `the rest of the pattern, after its leading .*, gets furthest from line 33, column 8 (byte 480 of 1001) to line 33, column 38 (byte 510 of 1001), after …, at …`, `matches from … to the text's end, … and expects more after …` or `starts nowhere in the text`; without `(?s)`, `.*` reaches only the first line. A stretch that starts in a hidden value isn't placed, since its place would tell how the value ends (feature `report.leading_wildcard_differences`). A pattern with a `.*` or `.+` further on, such as `(?s)order.*paid.*sent`, names the first text it needs after one of them that the text doesn't hold there: `the pattern needs "sent" after a .*, and the text doesn't hold it past line 2, column 13 (byte 28 of 50), after …, where what comes before that .* can first end`, or, without `(?s)`, `the text holds it only on a later line`. When it isn't such a text that is missing, as with `(?:paid|sent)` or `[0-9]+`, the line says how far the pattern matches, as above (feature `report.missing_text_differences`). The terminal prints them under the assertion, and cuts an `expected` or `actual` longer than 200 bytes there, saying its full length, which the report keeps whole up to 64 KiB of JSON (`expected_cut`, `actual_cut`) (feature `report.assertion_differences`).

A step whose telemetry holds a known credential or secret FAILs with reason `secret_in_telemetry`, and one whose read of a fake service holds one in what the application sent with `secret_sent_to_fake`, each with one `secret_scan` assertion per place (at most 20), whose `target` is the path and `actual` `[redacted]`.

#### Application logs

A scenario's or table's `app_logs` is the [application-log check](../guides/specifications.md#application-logs) of its window:

| Field | Type | When | Meaning |
|---|---|---|---|
| `check` | text | | `app-logs` |
| `result`, `cause`, `message`, `note` | text | `cause`, `message` and `note` when there are any | its result, and why |
| `lines_read`, `lines_parsed` | number | | the lines in its window, and how many of them parsed |
| `unparsed_count`, `first_unparsed` | number, text | `first_unparsed` when there is one | the lines that didn't parse, and the first, whole |
| `unmapped_count`, `unmapped_level`, `first_unmapped` | number, text, text | the texts when there is one | the lines whose level maps to none of the check's levels, the first such level, and the first such line, whole |
| `unexpected`, `unexpected_count` | list of objects, number | `unexpected` when there are any | each line at a failing level that `expect_logs` doesn't list, whole, with `level`, `message`, `time` and `line`, and how many there were |
| `expected` | list of objects | with `expect_logs` | each entry, with `level`, its `message` as compared, text or a mapping with its references replaced (as the specification gives it when a saved value is missing, which `problem` names), `count` when it gives one, `seen`, `result` and `problem`; `NOT_RUN` for one not seen when a step of the scenario or table didn't run |
| `secret_lines`, `secrets` | number, list of text | when its window holds a known credential or secret | how many lines hold one, and what they hold, never the value |

A run with `app_logs` has `app_log_secrets`, the whole log checked for known credentials and secrets:

| Field | Type | When | Meaning |
|---|---|---|---|
| `result` | text | | its result |
| `lines_read` | number | | the lines or log records read |
| `lines` | number | | those holding one outside every scenario's window |
| `secrets` | list of text | when there are any | what they hold, never the value |
| `message`, `note` | text | when there are any | why it didn't pass, and what else to know |

#### Approved transcripts and logs

A scenario's `transcript`, and a scenario's or table's `approved_log` ([Approved transcripts and logs](../guides/approvals.md)):

| Field | Type | When | Meaning |
|---|---|---|---|
| `result` | text | | `approved`, `not_approved`, `changed`, `too_large`, `not_written`, `unusable`, or `not_compared` when the scenario didn't pass on its own |
| `approved_path` | text | | the approved file's path |
| `approved_sha256`, `received_sha256` | text | when there is such a file | the SHA-256 of the approved file and of what this run received |
| `received` | text | when it was written | its path in the `received` folder |
| `bytes` | number | | its size, scrubbed |
| `lines_changed`, `diff`, `diff_more_lines` | text, list of text, number | when it is `changed` | how many lines were removed and added, such as `2 lines removed and 1 added`, the diff's first 40 lines, and how many more it has |
| `message` | text | when it isn't `approved` | why |

#### Identity check

The [identity check](configuration.md) before the first scenario:

| Field | Type | When | Meaning |
|---|---|---|---|
| `driver`, `path`, `user_id` | text | | as `identity_check` gives them |
| `result`, `reason`, `message` | text | `reason` and `message` when it didn't pass | its result, and why |
| `identities` | list of objects | | each identity checked, with `identity`, `result`, `cause` and `message` when it didn't pass, `status` (the answer's HTTP status), `expected` and `actual` (the two user IDs, when they differ and aren't hidden), `ids_hidden` (true when they are hidden, being at a sensitive path) and `duration_ms` |

An identity's `cause` is a [driver's cause](#causes) when its request failed, or one of:

| Cause | Means |
|---|---|
| `user_id_mismatch` | FAIL: the answer names another user than the binding's `values` for the identity; give the identity a token of that user, or correct the value |
| `unexpected_status` | FAIL: the answer's status isn't 2xx |
| `unreadable_body` | FAIL: the answer has no body, or one that isn't JSON; point `identity_check.path` at a path that answers with the calling user as JSON |
| `no_user_id` | FAIL: the body has no string or number at `identity_check.user_id` |
| `no_credential` | NOT_RUN: the identity's type is `none`, so it sends no credential |
| `minted` | NOT_RUN: a step of each scenario that uses the identity saves its credential, so there is none before the first scenario |
| `not_used` | NOT_RUN: no listed scenario uses the identity, so its credential isn't loaded |

#### Fixtures

`fixtures` has one entry per instance ([Fixtures](../guides/specifications.md#fixtures)). The terminal prints a `Fixtures:` line per instance, and a failed fixture or refresh with its steps before the scenarios.

| Field | Type | When | Meaning |
|---|---|---|---|
| `instance` | number | on a run with `environment` | the instance |
| `result`, `reason`, `message` | text | `reason` and `message` when there are any | its result, and why |
| `duration_ms` | number | | how long it took |
| `steps` | list of [steps](#steps) | | each step, with `phase: fixtures` |
| `credentials` | list of objects | | each minted identity a fixture feeds, with `identity`, `save`, `step` and, for a JWT, `expires_at` |
| `before_expiry` | text | with `refresh` | its `before_expiry` |
| `refreshes` | list of objects | with `refresh`, once one ran | each refresh, with `before` (the scenario it ran before), `identities`, `result`, `reason`, `message`, `duration_ms` and `steps`, whose `notice` says which credential expires when |

#### Instances

A run on [instances](../guides/parallel-instances.md) adds `instance` (its number) to each scenario, table and driver, and `instances`; so does an authoritative run on more than one instance; one on one instance adds only `instances`.

| Field | Type | When | Meaning |
|---|---|---|---|
| `prepare` | object | with a `prepare` script | its run, as an instance's `up` |
| `prepare_problem` | text | when `prepare` failed, so no instance started | why |
| `runs` | list of objects | | one per instance, below |
| `timing` | object | in a local run that took its instances and reached its end | where the time went, in milliseconds: `checking_ms`, from the start of the command to `prepare` without the wait for other runs, for reading and checking the suite and asking its drivers; `prepare_ms`; `up_ms`, the longest `up` of an instance, with the `down` that ran first when there was one, not counting one added later; `waited_ms`, the wait for other runs, for instance numbers and for `prepare`; and `scenarios_ms`, the longest an instance took for its drivers, fixtures and scenarios ([When getting ready is the slow part](../guides/environments.md#when-getting-ready-is-the-slow-part)) |

An instance:

| Field | Type | When | Meaning |
|---|---|---|---|
| `index`, `name` | number, text | | its number and name |
| `dir` | text | | its `PROCTOR_INSTANCE_DIR` |
| `logs` | text | | the folder of its `up.log` and `down.log` |
| `specifications` | list of text | | the ids it ran, in the order it took them from the queue, placed files included, and a file with `split: scenarios` under each instance that ran some of it |
| `target` | text | once Proctor read its binding, so never in `env down`'s report, which only runs `down` | its binding's `environment` |
| `binding_sha256` | text | in an authoritative run, once Proctor read its binding | the SHA-256 of the binding its `up` wrote |
| `up`, `down` | object | when they ran | `path`, `exit_code`, `timed_out`, `interrupted`, `error`, `duration_ms`, `log`, the path of its log, and, when it failed, `log_tail`, the log's last lines, [scrubbed](../guides/environments.md#logs-numbers-and-what-is-left-running) |
| `recovered_down` | object | when the run before on that number never finished its own `down` | the same fields, for the `down` run first |
| `left_running` | list of text | when there are any | each process `up` or `down` left in their process group, as `name (pid N)`, still running a second after `down` ended, which Proctor then stopped |
| `kept` | boolean | | `true` when the run ran against an instance [kept up](../guides/environments.md#keep-an-environment-up) by `proctor env up`, with `--reuse-instance`, without `prepare`, `up` or `down`, and the instance stays up |
| `added_after_ms` | number | when the run [added it](../guides/parallel-instances.md#how-many-instances) later | the time from the run's start until Proctor began to start it |
| `gone_on_without` | boolean | when true | the run added this instance, it didn't start or never got ready, and the run went on without it, so its `problem` isn't one of the run |
| `problem` | text | when it didn't start | why, given once for the scenarios NOT_RUN `instance_not_started` on it; for an instance added later, the run went on without it and its result didn't change |

### The authoritative report

`run --authoritative` reports the run report's `result`, `exit_code`, `aborted`, `reason`, `violations`, `errors`, `drivers`, `target`, `readiness`, `dirty_at_start`, `fixtures`, `app_log_secrets`, `identity_check`, `summary`, `scenarios`, `tables` and `received`, and these:

| Field | Type | When | Meaning |
|---|---|---|---|
| `mode` | text | | `authoritative`, or `rehearsal` |
| `approval_needed` | text | when no scenario ran because a code owner hasn't approved the head (INT-23, or ENV-07 for a base of another release series) | the commit to approve, which the job then gives `--approved-head` |
| `trust` | object | | below |
| `provenance` | object | | below |
| `protected_changes` | object | once compared | the [diff](#the-diff-report) of the protected files between the base and the tested commit |
| `requires_proctor` | text | when INT-22 refuses a used feature that came in a later release than `requires.proctor` names | the value to give `requires.proctor`, as in the validate report's `report.requires_proctor`, since this report has no `report` object |
| `instances` | object | once Proctor took the environment's scripts | [Instances](#instances), one entry for each instance it started |

`trust`:

| Field | Type | When | Meaning |
|---|---|---|---|
| `workflow_identity` | object or text | | the claims of the job's [OIDC token](../guides/ci-github.md#the-oidc-token): `repository`, `workflow_ref`, `workflow_sha`, `job_workflow_ref`, `job_workflow_sha`, `sha`, `event_name`, `run_id` and `run_attempt`; `unverified` before it was verified |
| `environment` | text | | `base` when the run [started it](../guides/ci-github.md#the-environment-from-the-base-commit) with the base commit's scripts, `approved_head` when it started it with the tested commit's, since `--approved-head` named the head the run tests ([When the base's environment is broken](../guides/ci-github.md#when-the-bases-environment-is-broken)) |
| `workflow_changed` | boolean or text | | whether the workflow that ran differs from the base's, in its content or file mode: the calling workflow (`workflow_ref`), then the job's (`job_workflow_ref`), which is another file when a reusable workflow holds the job. `true` when either is new or differs; `false` when both are the base's; `not_applicable` when one or both live in another repository, whose files Proctor can't compare, and one that doesn't is the base's; `unknown` when a comparison failed (MODE-04) or wasn't reached. A local reusable workflow between the two isn't compared; `proctor diff` lists it as [`workflow_changed`](diff.md#bindings-the-environment-and-the-gates) |
| `codeowners_errors` | list of text | | the errors GitHub reports for CODEOWNERS at the base |
| `unowned_protected_paths` | list of text | | each protected file whose CODEOWNERS rule names none of `protected_owners` |
| `unowned_protected_changes` | list of text | with a base | each protected file the change modifies, adds or removes, a moved file's old path included, that no rule in the base commit's CODEOWNERS gives an owner; any makes the run an integrity violation (INT-25), and `report verdict` rejects a report where it is missing or not empty |
| `suppressions_added` | list of objects | with a base | each lint, type-check or static-analysis suppression the change adds outside the protected paths, as `path` and `line`; non-empty fails the run (INT-26) unless `approved_head` is the head it tested |
| `repository_drivers_from_base`, `repository_drivers_not_in_base` | list of text | | see [In authoritative mode](../guides/repository-drivers.md#in-authoritative-mode) |
| `cli_commands` | text | | whether the cli commands could start ([A cli suite](../guides/ci-github.md#a-cli-suite)), below |
| `cli_files_changed` | list of text | | each changed repository file a command's `program` or fixed `args` name, as `<driver>.<command>: <path>` |
| `approved_head` | text | with `--approved-head` | the head it named |

`trust.cli_commands` is `not_used` (no cli driver), `unchanged` (the tested commit changes no protected file and no file a command names, so the commands and what they name are the base's), `approved` (it does, and `--approved-head`, recorded in `trust.approved_head`, named the tested head), `refused` (it does without that, `--approved-head` named another commit, the base or tested commit is unknown, or a cli driver's policy can't be read: INT-23, nothing ran) or `not_checked` (the run stopped before the check).

`provenance`:

| Field | Type | When | Meaning |
|---|---|---|---|
| `config` | text | unless the run was refused before it started | the configuration's path |
| `repository`, `tested_commit`, `parents`, `base` | text, text, list of text, text | | the repository, the commit tested and its parents, and the base commit |
| `pr_head` | text | with a pull request head | the pull request's head |
| `image` | object | when the binding gives one | the binding's `image`: `built_digest` and `running_digest` |
| `images` | object | when the binding gives them | each service's `built_digest` and `running_digest`, or, for a service a [compose job](drivers/programs.md#compose-jobs) runs, `built_digest` and `run_by`, the compose driver's name (feature `rep11.job_images`) |
| `programs` | object | when the binding gives them | each program's `path`, `built_sha256` and `running_sha256`, the SHA-256 Proctor read from the file |
| `sha256` | object | | the SHA-256 of each protected input, with a `protected_paths:<path>` key for each file only `protected_paths` protects (INT-16) |
| `proctor_version` | text | | the version of the `proctor` that ran |
| `environment` | text | | the binding's `environment`, instance 1's on more than one instance (each instance's is its `instances.runs[].target`), or `unnamed` |
| `ci_run_id`, `ci_run_attempt` | text | in GitHub Actions | the workflow run and its attempt |
| `run_id` | text | once the run started | the run's ID |
| `started_at`, `ended_at` | text | | when it started and ended |
| `inputs` | object | unless the run was refused before it started | the time limits and variables the run was given: [Inputs](#inputs); `report verdict` rejects a report without it or `config` |
| `platform` | object | | the machine Proctor ran on, as in the local report's [provenance](#provenance) |

A [rehearsal](../guides/ci-github.md#rehearsing-a-run)'s report has the same fields with `mode: rehearsal`, `trust.reason`, `trust.skipped` (each check it skipped, with its rule), and `skipped` as `trust.workflow_identity` and `trust.workflow_changed`.

### The validate report

| Field | Type | When | Meaning |
|---|---|---|---|
| `result`, `exit_code` | text, number | | as in the run report |
| `mode` | text | once it read the configuration | `local` |
| `report` | object | once it read the configuration | below |
| `drivers` | list of objects | `validate`, once the drivers started | [Drivers](#drivers) |
| `errors` | list of text | `validate`, when it was refused before it read the configuration, or the drivers couldn't check the steps | why ([Errors](#errors)) |
| `os_note` | text | from a `validate` that passes, when a scenario's `os` doesn't list this system | how many scenarios a run here leaves NOT_RUN, and the systems they name ([Scenarios for one system](../guides/specifications.md#scenarios-for-one-system)) |
| `notes` | list of text | from a `validate` that passes, when there are any | what the specifications rest on that may differ on another machine, and protected files without a code owner, and with `--commit` proofs an authoritative run refuses ([What validate notes](cli.md#what-validate-notes)) |
| `selection` | object | with `--only` | as in the run report: `only`, `selected` and `total`; `result` is then `partial` instead of `passed` |
| `git`, `note` | boolean, text | outside Git | `false`, and a note that the folder was read as it is |

`report`:

| Field | Type | When | Meaning |
|---|---|---|---|
| `commit` | text | with `--commit` | the commit checked |
| `config`, `protected_root` | text | | the configuration's path, and the protected folder |
| `specifications`, `scenario_ids` | list of text | | the specification files, and the scenario IDs they declare |
| `unlisted` | list of text | | the specification files under the protected folder that the manifest doesn't list |
| `sha256` | object | | the SHA-256 of each protected input |
| `findings` | list of objects | | each problem found, with `kind` (3 for invalid input, 4 for an integrity violation), `rule`, `path` and `message` |
| `warnings` | list of objects | from `validate`, when there are any | each warning, which doesn't change the result: `rule` (such as [EXE-19](rules.md#steps-and-execution-exe-fix-hnd)), `path` and `message` |
| `lowest_release` | text | from `validate`, when the specifications use a feature | the lowest release with every feature they use, `X.Y.Z` ([Requirements](../guides/install.md#requirements)) |
| `requires_proctor` | text | when INT-22 refuses a used feature that came in a later release than `requires.proctor` names, and from a `validate` that passes when `proctor.yaml` has no `requires` and this build knows its series | the value to give `requires.proctor` ([Requirements](../guides/install.md#requirements)) |
| `mutants`, `dimensions`, `discovery` | text | when the configuration names them | the mutants file, the dimensions file and the discovery file |

### The diff report

`diff --json`:

| Field | Type | When | Meaning |
|---|---|---|---|
| `result`, `exit_code` | text, number | | `compared` (0) when the two sides were compared, whatever changed, so `weakenings` and `protected_changes` tell a script what it found; `invalid` (3) or `integrity_violation` (4) when they weren't |
| `errors` | list of text | when they weren't compared | why ([Errors](#errors)) |
| `protected_changes`, `weakenings`, `additions` | number | when compared | how many protected files changed, and how many weakenings and [additions](diff.md#additions) there are |
| `diff` | object | when compared | below |

`diff`, which is also the authoritative report's `protected_changes`; [proctor diff](diff.md) describes each kind:

| Field | Type | When | Meaning |
|---|---|---|---|
| `base`, `head` | text | | the two sides compared |
| `files` | list of objects | | each protected file that changed, with `change` (`added`, `removed`, `modified` or `moved`), `path`, `from` (a moved file's old path), and `old_mode` and `new_mode` when its mode changed |
| `scenarios` | list of objects | | each scenario that changed, with `change` (`added`, `removed`, `modified`, `moved`, `renamed` or `reordered`), `id`, `file`, for a moved one `from_file` and `modified`, and for a [renamed](diff.md#renamed-scenarios) one `from_id`, its id in the base, `assertions_kept`, how many of the base scenario's verification assertions a shared step holds as they were, and `assertions_not_kept`, the rest, which its weakenings and changes account for |
| `weakenings` | list of objects | | each weakening, with `kind`, `detail` and `assertions_lost`, the place it applies to (`scenario` and `step`, `driver`, `mutant`, `proof`, `coverage`, or `file` and `route`), none for one in the configuration as a whole, and `changes`, the lines printed under it, when it has any |
| `additions` | list of objects | | each [addition](diff.md#additions), with the fields of a weakening |
| `driver_changes` | list of objects | | each driver change that isn't a weakening, with `driver`, `kind` and `detail` |
| `expectation_changes` | list of objects | | each changed action or expectation, with `scenario`, `step`, `what`, `from` and `to` |
| `assertion_moves` | list of objects | | each assertion that moved to another step sending the same request, with `scenario`, `from_step`, `to_step`, `assertion` and `value` |
| `added_steps` | list of objects | when a step was added | each added step, with `table` or `scenario`, `step`, `phase`, `do`, `identity`, `variant`, `with`, `timing`, `unless_passed` and `expect` |
| `information` | list of objects | when there is any | each piece of [information](diff.md#information), with `kind`, `detail`, and the place it applies to, `scenario` or `file` |

### The mutate report

`mutate --json` and `mutate --report` ([Mutation testing](../guides/mutation-testing.md)). A run refused before its copies start writes what a refused `run` writes, with the reason in `errors`, and one stopped by `validate`'s findings writes the validate report's `report`.

| Field | Type | When | Meaning |
|---|---|---|---|
| `result`, `exit_code` | text, number | | as in the run report |
| `mode`, `command` | text | | `local` and `mutate` |
| `aborted` | boolean | after an interrupt | `true` |
| `trust` | object | | as in the local run report |
| `provenance` | object | | `proctor_version`, `repository`, `config`, `mutants` (the mutants file), `sha256`, `started_at`, `ended_at` and `duration_ms` |
| `selected` | object | | `mutants` (those `--mutants` picks, or every one), `scenarios` (the IDs `--only` gives), and `killed_by_only: true` with `--killed-by-only`, with `baseline_scenarios` when the baseline ran only the mutants' `killed_by` (feature `mutate.killed_by_only_baseline`) |
| `logs` | text | | the folder of the scripts' logs |
| `prepare` | object | when `environment` has `prepare` | the `prepare` script's run, as `up` below |
| `baseline`, `mutants` | object, list of objects | | the unchanged copy and each mutant, below |
| `counts` | object | | how many mutants had each verdict |
| `stopped` | text | when the run stopped before every mutant ran | why, such as a baseline that didn't pass |
| `leftovers` | list of text | when a copy, or the record that its instance is up, couldn't be removed | the folders and files left behind |

The baseline and each mutant:

| Field | Type | When | Meaning |
|---|---|---|---|
| `id`, `title` | text | `title` when the mutant has one | the mutant's `id` and `title`, or `baseline` |
| `verdict`, `message` | text | `message` when there is one | its verdict, and why |
| `killed_by`, `edits` | list | a mutant that declares them | its `killed_by`, each entry the id of a scenario or an object with `scenario`, `step` and, when it names one, `check`, and its edits |
| `harmless` | boolean | for an edit declared [harmless](../guides/mutation-testing.md#harmless-edits) | `true`: nothing may catch it; its verdict is then `harmless`, `false_alarm`, `error` or `not_run` |
| `files` | list of objects | a mutant whose edits were applied | each file edited, with `file`, `sha256_before` and `sha256_after` |
| `failed_scenarios`, `error_scenarios` | list of text | `error_scenarios` when there are any | the scenarios that failed, and those that errored |
| `failures` | list of objects | when a scenario failed | below |
| `first_error` | object | below | below |
| `run_result`, `summary` | text, object | once its scenarios ran | the run's `result` and [summary](#summary) |
| `up`, `down` | object | when they ran | `path`, `exit_code`, `timed_out`, `interrupted`, `error`, `duration_ms` and `log`, the file that holds the script's output, and, when it failed, `log_tail`, the log's last 20 lines with secrets hidden as in a `run` (feature `mutate.log_tail`) |
| `left_running` | list of text | when there are any | as an instance's |
| `duration_ms` | number | | how long the copy took, or, for a harmless edit that ran more than once, its copies together |

`failures` has one entry per scenario that FAILed, in run order: `scenario`, `table` for a table case, `reason` when the scenario or that step has one, and, from the first step that failed, or, for a `killed` mutant whose `killed_by` names a step, from that step and check, `step`, `case`, `message` and `assertion` (`kind`, `target`, `claim`, and `message`, the line the terminal prints for it: what was expected and what came back, secrets and credentials shown as `[redacted]` as in a `run` report). A scenario that failed after its steps passed, such as on its application log or transcript, has only `reason` and `message`.

`first_error`, on a copy whose verdict is `error` after its scenarios ran, names what kept it from a verdict: the first ERROR scenario, or else the first NOT_RUN one, with `scenario`, `table`, `result`, `reason`, `cause` and `message`, and `phase`, `step` and `case` from its first ERROR step; for `environment_not_ready`, `message` is the run's readiness message. The terminal prints it under the copy's line as `first error: <scenario> step <step>: ERROR (<reason>, cause <cause>): <message>`, and its progress line without the message (feature `mutate.first_error`). A secret any copy learned is hidden in the messages of them all.

### The discover report

`discover --json` and `discover --report` ([Discovering cases](../guides/discovery.md)). A run refused before it starts writes what a refused `run` writes, with the reason in `errors`, and one stopped by `validate`'s findings writes the validate report's `report`.

| Field | Type | When | Meaning |
|---|---|---|---|
| `result`, `exit_code` | text, number | | `no_counterexample` (0), `counterexample` (1), `inconclusive` (2), `error` (2) when a script failed, the reference's included, or what the campaign runs couldn't run, `invalid` (3) when the drivers refused the configuration before any part ran, or `integrity_violation` (4) when they refused it for an integrity violation, then or in a later run |
| `mode`, `command` | text | | `local` and `discover` |
| `aborted` | boolean | after an interrupt | `true` |
| `trust` | object | | `authoritative: false`, and why |
| `provenance` | object | | `proctor_version`, `repository`, `config`, `discovery` (the campaign file), `sha256` (each file the run read, as `validate`'s, with each file domain's `from` file the generator read), `started_at`, `ended_at` and `duration_ms` |
| `replay`, `promote` | text | with `--replay`, `--promote` | the report replayed, and the folder counterexamples were promoted to |
| `logs` | text | | the folder of the scripts' logs |
| `prepare`, `up`, `down` | object | when they ran | as the mutate report's `up`, with `log_tail` when one failed |
| `left_running` | list of text | when there are any | as an instance's |
| `generator` | object | | `campaign_sha256`, the SHA-256 of the whole campaign file |
| `seeds` | list | | the campaign's seeds, empty when it gives none |
| `budget` | object | when the campaign gives one | the campaign's budget (`cases`, `wall`, `shrink`) |
| `complete` | boolean | | `true` when nothing stopped or cut the run short, and no run left state behind |
| `truncated` | text | when `budget.wall` ran out with rows left | why |
| `families` | list of objects | | one per table in `cases`, below; empty with `--replay` |
| `executed` | number | | the generated rows that ran to a pass or a failure |
| `counterexamples` | list of objects | | below; empty with `--replay` |
| `replayed` | list of objects | with `--replay` | one per counterexample of the report, below |
| `promoted` | list of objects | with `--promote` | one per counterexample promoted, below |
| `checkpoints` | list of objects | with `checkpoints`, without `--replay` | one per scenario, below |
| `implications` | list of objects | with `implications`, without `--replay` | one per implication, below |
| `implication_counterexamples` | list of objects | when an implication's `then` failed | below |
| `sequences` | list of objects | with `sequences`, without `--replay` | one per entry, below |
| `sequence_counterexamples` | list of objects | when a sequence caught something | below |
| `faults` | object | when the campaign has `faults`, without `--replay` | below |
| `reused_instance` | whole number | with `--reuse-instance` | the kept-up instance the campaign ran against (feature `discover.reuse_instance`) |
| `expectations` | object | when the campaign has `expectations`, without `--replay` | below |
| `differential` | object | when the campaign has `differential`, unless `--replay` holds no difference | below |
| `catalogue` | list of objects | when the campaign has `catalogue`, without `--replay` | one per entry, in the file's order, below |
| `inconclusive` | list of text | when the run was inconclusive or stopped, or a table's own row gave neither a pass nor a failure beside a counterexample | each reason |
| `stopped` | text | when a script failed, what the campaign runs couldn't run, or an integrity violation stopped the run | why |
| `leftovers` | list of text | when a copy, or the record that its instance is up, couldn't be removed | the folders and files left behind |
| `summary` | text | | the summary line: a part for each key of the campaign, in the order `cases`, `checkpoints`, `implications`, `sequences`, `faults`, `expectations`, `differential`, `catalogue`, each after a semicolon, such as `found no counterexample in 58 generated cases that ran, from seeds 1, 2, 3; ran 3 of 3 scenarios with a fault: 3 as expected, 0 counterexamples, 0 unexercised`; with `--replay`, a part for each kind of counterexample replayed, in the order `cases`, `sequences`, `faults`, `differential`, such as `replayed 1 of 1 counterexample of cases from report.json: 1 reproduces, 1 of them only with the original row, not the shrunk one`, with `, <n> discarded` when any were; when no part gave a result, such as when `up` failed, `no part ran: <reason>`; when an integrity violation stopped the run after a part ran, `no result counts: <reason>` |

Each family: `table`, `specification`, `max_discard` when given, `possible` (how many cases the table has, when all of them fit the budget), `all_tried` (whether every possible case ran to a pass or a failure) and `sampled` (why its cases were a sample, when they were) ([Every possible case](../guides/discovery.md#every-possible-case)), the counts `requested`, `generated`, `duplicate`, `discarded` (refused by the checks before it ran), `unjudged` (gave neither a pass nor a failure, which makes the run inconclusive), `executed` (`passed` plus `failed`), `passed`, `failed` and `not_run`, summed over its seeds or, with `possible`, for every possible case, `duration_ms` (how long its cases took, shrinking left out), `unvaried` (`true` when two or more rows ran and nothing its `expect` saw varied, a list or mapping that `observed` leaves out included), `seeds` with the same counts for each `seed`, empty with `possible`, `required` (each `class`, whether it was `exercised`, how many `rows` that ran hold it, how many of them `passed`, and `observed`, what those rows saw at the paths whose values varied over all rows), `exercised` (every class of its domains that a row that ran hit), `observed` (the values its `expect` saw in the rows that ran, [What the rows saw](../guides/discovery.md#what-the-rows-saw), one entry per `step` and `path`: `rows`, how many rows had a single value there, `distinct`, how many different ones, `values`, each `value` as JSON text, with secrets hidden, and its number of `rows`, most frequent first, only when at most 5 are distinct, and `missing`, how many rows had nothing there; the paths whose values varied come first), `ran_cases` (each generated row that ran to a pass or a failure: `case`, `result`, `passed` or `failed`, and `row`, the row as one line of YAML), `written_failed` (when the table has a counterexample, each of its own rows that failed too: `case`, an assertion's fields for the first it failed, and `invariant`, [Every failure](../guides/discovery.md#every-failure)), `discards` (each discarded row's `case` and `reason`) and `unjudged_cases` (each unjudged row's `case`, `reason` and `row`, as a counterexample's `original`).

Each counterexample: `table`, `specification`, `seed`, left out when every possible case ran, and `case` (those of the simplest row that failed, [How a run goes](../guides/discovery.md#how-a-run-goes)), `assertion` (`step`, `kind`, `target`, `claim`, its place in a list of claims, counted from 0, and `message`, as the terminal prints it, for the shrunk row; for a failure of the application's log, `step` is `app-logs`, `kind` is `unexpected_log`, `secret_in_log` or, for a scenario, `expected_log`, `target` is what identifies it, such as `ERROR seat sold twice`, and `message` holds the line, [The application's log](../guides/discovery.md#the-applications-log)), `invariant` when the row left state behind ([State left behind](../guides/discovery.md#state-left-behind)), the environment invariant that didn't hold after it, with `assertion` its failing one and `step` its id, `original` and `shrunk` (each `row`, the row as one line of YAML, and `files`, each file cell's `column`, `path`, `edits` and `content`), `original_message`, the original row's message, when it differs, `shrink` (`result`: `minimal`, `budget_spent`, `flaky`, `unconfirmed` or `stopped`, `attempts`, the runs it took, including the run again before shrinking and the up to five after it, and `reason` when flaky, unconfirmed or stopped), `also_failed`, the other generated rows that failed the same assertion, each its `case` and `message`, `found_while_shrinking`, the case whose shrinking made its row, when one did, `other_failures`, the other assertions its shrunk row fails ([Every failure](../guides/discovery.md#every-failure)), each with an assertion's fields, `invariant` for an environment invariant's, and `after_skipped_act` as a step's in the run report, and `skipped_cleanup`, the ids of the cleanup steps that didn't run as `cleanup_unguarded` in the shrunk row's run ([State left behind](../guides/discovery.md#state-left-behind)).

Each checkpoint ([Checkpoints](../guides/discovery.md#checkpoints)): `scenario`, `specification`, `steps` (how many the scenario has), `status` (`held`, `caught`, `inconclusive` or `not_run`), `checked` (the prefixes, by their last step's number, after which the invariants were judged, the whole scenario's included), `discards` (each discarded prefix's `step` and `reason`; one discarded for the application's log alone is in `checked` too, since its invariants held), `catches` (each failing assertion of each invariant that failed: `step`, the prefix's last step's number, `step_id`, `invariant` and `assertion`, as a counterexample's) and `reason`, why it wasn't checked after every step.

Each implication ([Implications](../guides/discovery.md#implications)): `id`, `on`, `status` (`exercised`, or `unexercised` when `if` matched no fact), `facts` (the facts of `on`'s steps it saw), `applied` (those `if` matched), `held`, `failed`, and `problems`, when `if` or `then` couldn't be prepared, or when a scenario or case of `on` gave neither a pass nor a failure, so facts may be missing, or failed only on the application's log; each one makes the run inconclusive. Each implication counterexample: `implication`, `on`, `scenario` (the scenario's or case's id), `table` (for a table's case), `row` (for a generated row: `row` and `files`, as a counterexample's), `step`, `assertion`, `also_failed`, the other scenarios and cases that failed the same assertion of the implication, and `other_failures`, the other assertions of its `then` that the same fact failed, as a counterexample's.

Each sequence entry ([Sequences](../guides/discovery.md#sequences)): `id`, `from`, `specification`, `status` (`ran`, or `not_run` when its template was refused), `reason` (why it didn't run, or why some of its sequences didn't), `possible`, `all_tried`, `sampled`, the counts and `seeds` as a family's, `must_see` when the entry has it (for each outcome `on`, `if` as one line of YAML, `status`, `facts`, `applied` and `problems`, as an implication's), `model` when the entry's has states (`states`, each a `state` and its `status`, and `moves`, each an `operation`, the `state` it is made in, `to`, the state it changes to or `refused`, and its `status`: `searched` or `not_searched`), `discards`, and `unjudged_cases` (each unjudged sequence's `case`, `reason` and `steps`, as a sequence counterexample's `original`). Each sequence counterexample: `sequence`, `from`, `specification`, `seed`, `case`, `catch` (`kind`: `step`, `invariant` or `app_log`; `step`, the number of the step it failed in or after; `operation`, the template step there; `state` and `move`, for a step that is a move of a model with states, the state it was made in and the one it changes to, or `refused`; `invariant`, for kind `invariant`; and `assertion`, whose `step` is the step's id as the sequence ran it, such as `rename.2`), `original` and `shrunk` (the template step ids, in order, each followed by its arguments as one line of YAML when the entry gives it `arguments`, such as `put {key: a, value: 2}`, [Arguments and a model](../guides/discovery.md#arguments-and-a-model)), `original_message`, `shrink`, `also_failed`, `found_while_shrinking` and `skipped_cleanup`, as a counterexample's, and `other_failures`, the other failures of its shrunk steps, each as a `catch`.

`faults`: the counts `ran` (runs that passed or failed), `as_expected`, `counterexamples`, `unexercised`, `discarded` and `not_run`; `controls`, each scenario's run without a fault ([Faults](../guides/discovery.md#faults)): `scenario`, `specification`, `status` (`passed`, `failed`, `discarded` or `not_run`), `assertion`, `other_failures` and `skipped_cleanup` when it failed, as a counterexample's, and `reason`; and `runs`, one for each fault and scenario, in the campaign's order: `fault`, `driver`, `expect`, `scenario`, `specification`, `step` (the step added first, as one line of YAML), `status` (`passed`, `failed`, `discarded`, or `not_run`, also when the scenario's control didn't pass), `fired` (whether the fake recorded anything this fault changed, when the run passed or failed and the fake could be read), `verdict` (`as_expected`, `counterexample`, `unexercised` when the fault never fired, or `inconclusive`), `assertion` when it failed an assertion of a step or on the application's log, or left state behind (as a counterexample's), `invariant` when that is what it is about, `other_failures` and `skipped_cleanup`, as a counterexample's, and `reason` for a counterexample, an unexercised run or a discard.

`expectations` ([Expectations](../guides/discovery.md#expectations)): the counts `killed`, `checks_nothing`, `not_mutated` and `inconclusive`; `baselines`, each listed scenario's run unchanged: `scenario`, `specification`, `status` (`passed`, `failed`, `discarded` or `not_run`), `assertion`, `other_failures` and `skipped_cleanup` when it failed, as a counterexample's, and `reason`; and `results`, one for each assertion of the scenarios' `steps`, in the scenarios' order and then the order the specification writes them: `scenario`, `specification`, `step` (its id), `matcher`, `path`, `claim` (for one claim of a list, counted from 0), `bound` (`at_least` or `at_most`, for one bound of a `length` range), `original` and `mutated` (the value as written and as changed, as one line of YAML, with secrets hidden; neither for `present` and `absent`, and no `mutated` when it wasn't changed; a `not_mutated` one has it when its change was refused, or failed without showing that the expectation can), `status` (`killed`, `checks_nothing`, `not_mutated` or `inconclusive`), `reason` for every status but `killed`, and `assertion` (as a counterexample's) for the changed assertion that failed, when `killed`, or another one that failed, when `inconclusive`, with what else failed as `other_failures`.

`differential`: `reference` (the names of the variables the reference's `up` gets), `compare`, `logs` (the reference instance's log folder), its `up` and `down` and `left_running`, as the run's own, `tables` and `counterexamples`, both empty with `--replay`. Each table: `table`, `specification`, `cases` (the generated rows that ran in `cases`), `compared`, `differing`, `discarded`, `unjudged` (couldn't be compared, which makes the run inconclusive), `not_run`, `max_discard` when its `cases` entry gives one, `discards` (`case` and `reason`) and `unjudged_cases`, as a family's. Each counterexample: `table`, `specification`, `seed`, `case`, `step` and `path` (where the facts first differ), `application` and `reference` (each `found`, whether the path held a value, and `value`, a text as it is and anything else as JSON, with secrets hidden), both as the shrunk row's, `original_message`, the original row's two values when they differ, `original`, `shrunk`, `shrink` and `found_while_shrinking` as a counterexample's above, `also_differed`, the other cases that differed at the same step and path, each its `case` and, as `message`, its two values, and `other_differences`, the other places where its shrunk row differs, each a `step`, `path`, `application` and `reference`.

Each replayed counterexample ([Replaying and promoting](../guides/discovery.md#replaying-and-promoting)): `key` (`cases`, `sequences`, `faults` or `differential`), what it is (`table` and `case` for `cases` and `differential`, `sequence` and `case` for `sequences`, `fault` and `scenario` for `faults`), `status` (`reproduces` when any of its runs reproduces, `discarded` when none does and one was discarded, otherwise `does_not_reproduce`) and `runs`, in the order they ran: each `input` (`original` or `shrunk` for a row, steps or difference, `fault` for a fault), `status` (`reproduces`, `does_not_reproduce` or `discarded`), `reason`, and what it met: `assertion` for a row or a fault, `catch` for steps (as a sequence counterexample's), and `step` and `path` where a difference's facts differed.

Each promoted counterexample: `key` and what it is, as a replayed one's, `input` (`shrunk`, `original` or `fault`: what was written), `file` (the YAML written), `copy` (for a row with a file cell, where each file goes), `rerun` (the counterexample run again from the file, without the generator: `reproduces`, `does_not_reproduce` or `discarded`), `reason`, and for steps `findings`, what `validate` reports on the scenario.

Each catalogue entry: `id`, `requirement`, `result` (`checked` when every check passed, `counterexample` when a check failed, `partly_checked` when some passed and the others were discarded or not run, `drift` when none ran to a pass or a failure) and `checks`, one per `checked_by` name, in order: `id`, `kind` (`scenario`, `table`, `table_case` or `invariant`, once the run got far enough to look it up), `specification` for a scenario, table or table case, `status` (`passed`, `failed`, `discarded` or `not_run`), `case`, the table's case that failed, `assertion` when it failed (as a counterexample's, `step` naming the step or invariant), `also_failed`, a table's other cases that failed, `other_failures` and `skipped_cleanup`, as a counterexample's, a table's `other_failures` also holding what each other case failed that no earlier one did, with its `case`, and `reason` when it was discarded or not run.

### The prove report

`prove --json` and `prove --report` ([Proofs](proofs.md)), feature `proofs.report`. A `prove` refused before its first proof writes what a refused `run` writes, with the reason in `errors`, and one stopped by a mistake in the project's files writes the validate report's `report`.

| Field | Type | When | Meaning |
|---|---|---|---|
| `result`, `exit_code` | text, number | | as in the run report: `invalid` with an INVALID proof, else `failed` with a BROKEN one, else `error` with an UNKNOWN one; with `--mutate`, a mutant counts too ([Mutants](proofs.md#mutants)) |
| `mode`, `command` | text | | `local` and `prove` |
| `aborted` | boolean | after an interrupt that left a proof unsettled | `true` |
| `errors` | list of text | when the temporary files couldn't be removed, or the report couldn't be written at the end | why ([Errors](#errors)) |
| `trust` | object | | as in the local run report |
| `provenance` | object | | as in the local run report, without `inputs`; `worktree_dirty` compares the tree with the commit before the first proof and after the last ([Provenance](#provenance)) |
| `counts` | object | | how many proofs had each verdict: `PROVEN`, `BROKEN`, `UNKNOWN` and `INVALID`, 0 included |
| `mutants` | object | with `--mutate` | how many mutants had each verdict: `killed`, `killed_by_panic`, `survived`, `killed_elsewhere`, `harmless`, `false_alarm`, `unknown`, `invalid` and `not_run`, 0 included |
| `proofs` | list of objects | | each proof, in the order of the manifest and its files, below; with `--mutate`, only those that list mutants, and with `--another-result`, only the one it names |

Each proof:

| Field | Type | When | Meaning |
|---|---|---|---|
| `id`, `name`, `function` | text | | as its file gives them |
| `file` | text | | the proof file, from the repository's top level |
| `verdict` | text | | `PROVEN`, `BROKEN`, `UNKNOWN` or `INVALID` ([Results](proofs.md#results)) |
| `cases` | number | PROVEN | in how many cases the formula and the compiled function were compared, and agreed |
| `assumes` | text | PROVEN and BROKEN, for a function a [language program](language-programs.md) translates | what the translation takes for granted, in the program's words |
| `trusts` | list of text | PROVEN, when there is something | what the proof rests on that Proctor doesn't check, as the terminal shows it behind `trusts:` ([What a proof trusts](proofs.md#what-a-proof-trusts)) |
| `notes` | list of text | PROVEN, when there is one | which rules check nothing or aren't needed, what the function changes that no rule speaks of, and which calls the proofs of the called function don't cover, each as the terminal shows it behind `note:` ([Notes](proofs.md#notes)) |
| `breaks` | text | BROKEN | the rule the input breaks, `it panics:` with the panic and its place, or `refuses` with the entry whose wrong result the rules accept, and that result |
| `with` | list of objects | BROKEN, when the function has parameters | the input: the `name` and `value` of each parameter, and of each field of a struct, such as `account.spent`, but for the fields of a nil pointer. A list or a text is one entry with all its items |
| `gives` | text | BROKEN, unless it panics | what the compiled function returned, such as `result = 42`, or `left = 7, err = nil, after(account.spent) = 7`, or `result = -1, after(x) = [0, 9]` for a function that takes a list |
| `rule` | text | INVALID | the ID of the rule that refuses the proof, such as `PRF-04` |
| `why` | text | UNKNOWN and INVALID | the reason, which for INVALID starts with `rule` |
| `another_result` | object | PROVEN, with `--another-result` | the answer to [`--another-result`](proofs.md#another-result): `found`; when it is true, `with`, `gives` and `accepts`, a list of objects with `name` and `value` like `with`, for what the other result has different; `only_this` and `undecided`, for how many inputs the rules accept only what the function gives and for how many Proctor can't tell, with `why`; `unnamed`, what the function gives that no rule of `ensures` names; and `unread`, the fields of a result, or that the function sets, that no rule can read yet |
| `mutants` | list of objects | with `--mutate` | each mutant of the proof, in the order of its file: `id`, `title`, `verdict` ([Mutants](proofs.md#mutants)), for `killed`, `killed_by_panic`, `killed_elsewhere` and `false_alarm` the `breaks`, `with` and `gives` of the proof with the edit, and for every verdict but `killed` and `harmless` the `why` |

A `value` is always text: `nil` or `not nil` for an error or a pointer, `true`, `false` or a whole number's digits such as `"18446744073709551615"`: many JSON readers round a number beyond 2^53, and text keeps every digit. A list is written as the terminal shows it, such as `[1, 0]`, `[{X: 1, Y: 2}]`, `[]` or `nil`, with its spare items and the memory it shares behind it, and a text in quotes, such as `"a\xff"` ([Rules about lists and text](proofs.md#rules-about-lists-and-text)). A control or direction character in a text, such as in a proof's name, is written as the terminal shows it, such as `\x1b`.

### The env report

`env up --json`, `env down --json`, `env status --json` and `env clean --json` ([Keep an environment up](../guides/environments.md#keep-an-environment-up)) print it on stdout instead of their lines, and their messages still go to stderr (feature `env.json`):

| Field | Type | When | Meaning |
|---|---|---|---|
| `command` | text | | `env up`, `env down`, `env status` or `env clean` |
| `result`, `exit_code` | text, number | | as in the run report: `passed` and 0 when the command did what it was asked |
| `aborted` | boolean | `env up`, when an interrupt stopped it before the instance was kept up | `true`; the instance isn't kept up (feature `env.aborted`) |
| `errors` | list of text | when there are any | each message the command wrote on stderr, such as a refusal or a script that failed ([Errors](#errors)) |
| `instances` | object | `env up` once it took a number; `env down` once it read the configuration | [Instances](#instances): `env up`'s one instance, with `kept: true` once it is kept up, and each instance `env down` ran `down` for, none when nothing was kept up; `specifications` is empty |
| `status` | list of objects | `env status`, when it read the configuration | each of the project's instances that is up, below; empty when none is |
| `checkouts` | list of objects | `env status`, when it read the configuration | the folder each of the project's checkouts keeps, below |
| `removed` | list of objects | `env clean`, when it read the configuration | each folder it removed, below; empty when none was |

An instance `env status` lists:

| Field | Type | When | Meaning |
|---|---|---|---|
| `index`, `name` | number, text | | its number and name |
| `kept_since`, `checkout` | text | when it is kept up | when `env up` started it, and the checkout it started from |
| `this_checkout` | boolean | when true | it was started from this checkout |
| `kept_problem` | text | when its record of being kept up can't be read | why |
| `left_up` | boolean | when true | a run or `env up` started it and never ran its `down`; the next one to take the number runs `down` first |
| `in_use` | boolean | when true | a run holds its number now |

A folder in `checkouts` or `removed`:

| Field | Type | When | Meaning |
|---|---|---|---|
| `checkout` | text | when it can be told | the checkout's path |
| `folder`, `bytes` | text, number | | the folder, and the size of the files in it |
| `last_used` | text | when it is recorded | when a command last used the folder |
| `this_checkout` | boolean | when true | the command runs in this checkout |
| `gone` | boolean | when true | the checkout no longer exists |
| `problem` | text | when there is one | the folder's checkout can't be told, so Proctor never removes it; its removal hasn't finished, which the next one does; or a part of it can't be read, so `bytes` is too low |

### The other reports

`drivers pin --json` ([Pinning](../guides/repository-drivers.md#pinning)):

| Field | Type | When | Meaning |
|---|---|---|---|
| `result`, `exit_code` | text, number | | as in the run report |
| `config` | text | | the configuration it read |
| `drivers` | list of objects | | each driver it checked, once every one started in its image: `name`, `was` (the image it named before), `image` (the image it names now), `digest`, `platforms` (those its image's index lists, empty for an image of one platform), `version` (the version the driver gave when it started), `start_ms` (how long it took to answer hello) and `status` (`changed` or `unchanged`) |
| `written` | boolean | | whether it wrote the configuration |
| `errors` | list of text | when it refused or failed | why ([Errors](#errors)) |

`report show --json`: `result`, `exit_code`, `report` (the report read), `scenarios`, each named scenario and table case as [the run report](#scenarios) gives it, and `tables`, each named table as the run report's `tables` gives it, with the log lines that failed it. Numbers are shown as the report holds them, never rounded.

`version --json`: `result`, `exit_code`, `version`, `protocol` (the [driver protocol version](driver-protocol.md#versions)) and `features`, an object from each feature's name to the release that brought it.
