# Upgrading

Proctor isn't backward compatible: each release series, such as 0.24, reads only projects written for it, and refuses one written for another with INT-22 ([Requirements](install.md#requirements)). This page lists, for each series, what a project must change to move up to it from the series before. To move up several series, make the edits of each series in between, oldest first.

## Every move

- Install the new release, run `proctor validate`, and fix what it reports: it names each old form it refuses, and each feature that needs a later release than `requires.proctor` names.
- Set `requires.proctor` to the new series, such as `"0.25"`.
- In CI, move the series the job installs, `setup-proctor`'s `version` or the variable the workflow gives it, such as `PROCTOR_SERIES`, in the same change ([In CI](install.md#in-ci)). `report verdict --proctor-version` takes the release `setup-proctor` installed, its `version` output, not the series.
- The pull request that moves the series can't pass with the base commit's environment, whose `proctor.yaml` names the old series (ENV-07): it always needs a code owner's approval and `--approved-head` ([When the base's environment is broken](ci-github.md#when-the-bases-environment-is-broken)).
- Approve transcripts and logs again where a step's result or a log line changed ([Approved transcripts and logs](approvals.md)).
- The [driver protocol](../reference/driver-protocol.md) has been version 2 since 0.8.0, so a repository driver needs no edit after 0.8 unless its series says so.

## 0.24 to 0.25

- `environment` is required: `validate` refuses a `proctor.yaml` without it with one ENV-08 finding (exit 3), and so do `mutate`, `discover`, `approve` and `env`, where only a local `run` refused it and `validate` passed. `mutate` reports it as ENV-08, not MUT-01, and `run --reuse-instance`, `validate --reuse-instance` and `env` as ENV-08, not ENV-06. A suite that only validated, such as a fixture checked by another suite, gives `environment: { up, down }` with scripts, which `proctor init` writes ([Environments](environments.md)).
- `environment.instances.max` caps the instances of one project alive at once on the machine: those kept up with `proctor env up`, those runs hold, and the copies of `mutate` and `discover`. A run or `env up` that would need a number above it is refused (exit 3, ENV-02), naming what holds the others. A project whose suites run side by side, such as two checkouts or a run beside a kept-up instance, with `max: 1`, raises it. A `differential` discovery needs `max` of at least 2 (DSC-07).
- Without `-c`, a command reads the nearest `proctor/proctor.yaml` from the current folder, or the folder `-r` names, up to the repository's top level, not the top level's. Run from the top level, or give `-c`, where a subfolder has a `proctor/` folder of its own. Without `-c`, `diff`, `run --authoritative` and `ci approval` are refused (exit 3, MODE-01) when the nearest one differs in the base commit or the head, such as when the change removes a subfolder's suite: a CI job run from a subfolder gives `-c`.
- A flag given an empty value, a list with an empty item, such as `--only a,,b`, or a duration that isn't positive is refused (exit 3), and so is an empty argument; the duration is named as given, such as `--start-timeout must be a positive duration, got 0`. A script that passed `--only ""` to mean every scenario leaves the flag out.
- `proctor diff --base X` alone compares with `HEAD`. Its refusals read `proctor diff: <RULE>: <message>` on every path.
- Rule IDs and exit codes:
  - A commit the repository lacks is INT-08 in `diff`, an authoritative run and `ci approval`, where some of them gave INT-09; `validate --commit` refuses it as a bad flag value with no rule ID (exit 3), as before, now in the words `proctor validate: --commit: commit "X" isn't in this repository; check the name, or fetch the commit`.
  - A `-c` that isn't a clean path from the top level, or has no folder in its path, is MODE-01 (exit 3) in every command, where `diff` gave INT-08 or INT-01 (exit 4). A command that reads the working tree (`validate` without `--commit`, a local `run`, `mutate`, `discover`, `approve`, `drivers pin` and `env`) also refuses, before anything starts, a `-c` that names no file or names a folder, and, without `-c`, a repository with no `proctor/proctor.yaml` in the folder or a folder above it, as MODE-01 (exit 3), where it gave INT-01 (exit 4); a command that reads a commit still reports a configuration the commit lacks as INT-01 (exit 4).
  - `ci approval` without `GITHUB_TOKEN` or `GITHUB_REPOSITORY`, or with a `GITHUB_REPOSITORY` that isn't `owner/name`, is MODE-07 (exit 3), where it was INT-23 (exit 2).
  - An `official` name that isn't an official driver, and a repository driver without `image` under `--drivers-in-images`, are INT-12 (exit 3) from `validate`, where they failed when the driver started (exit 2).
  - `discover --authoritative` is refused under OD-15 (exit 3), as `mutate --authoritative` is.
  - `proctor sims download DIR` refuses a `DIR` that is a file or a symbolic link with exit 3, saying which, where it exited 2.
  - `proctor help` given a name that is no command, such as `proctor help foo`, exits 3, where it exited 0; `proctor completion` alone prints its help on stderr and exits 3, as the other commands that only group commands do, where it exited 0, and `proctor help` lists it ([`proctor completion`](../reference/cli.md)).
  - `env status` exits 2, with why on stderr, when it can't tell whether a run holds an instance's number, where it said nothing.
  - `proctor-sim` refuses a bad, unknown or valueless flag in one line naming the flag and what it takes, an empty item in `ses --identity`, such as an unset variable, an argument after `help` or `version`, and an argument to `otel` or `ses`, each with exit 2, where it accepted them or ignored the argument; `proctor-sim MODE -h` prints the mode's flags on standard output.
  - `diff -r` beside `--base-dir` or `--head-dir` is refused.
- `--report` inside the protected paths, the configuration's folder, a `protected_paths` entry, `.github/`, a `CODEOWNERS` file or `.gitattributes`, `.gitmodules` or `.lfsconfig`, is refused before anything starts (exit 3), also when another refusal comes first, decided by the folders the path reaches, whatever its letter case; a part of the path that doesn't exist yet is compared without letter case, so `--report Codeowners` is refused too, and a protected path in a folder that doesn't exist yet is refused as protected, where it was told to create the folder. `protected_paths` is read from the working tree's configuration before any other refusal, and an authoritative run checks the path again against the tested commit's. When Proctor can't read the protected paths, such as for a bad `-c` or a configuration that doesn't load, it writes no report inside the repository and says so on stderr (`proctor <command>: no report written to FILE: it is inside the repository, and Proctor couldn't read the protected paths (…); give a path outside the repository`); a path outside it is written, so a refusal for a bad `-c` or `-r` is in the report, where it was dropped. A refusal before the command starts writes `--report` with or without `--json`, where it needed `--json`, and one that can't says `no report written: <why>`. An authoritative run with a bad `-c` reports MODE-01 alone, without the INT-08 it added. A `--report` that ends in a separator, such as `out/r.json/`, is refused as naming a folder, where `out/r.json` was written. A name in another Unicode form than a protected entry, composed or decomposed, is refused as protected. A `--report` in another Git repository than `-r`'s, or given when `-r` isn't one, is also judged against that repository's protected paths: those of the nearest `proctor/proctor.yaml` above its folder, and `.github/`, `CODEOWNERS` and the others in any case. Whether the report's folder can be written is asked of the system, so Proctor creates no file there, and `--report` is refused on a system other than Unix.
- Paths are read as the system reads them: `--report`, `--received`, `--browser-screenshots`, `discover --promote`, `mutants html --out` and `-r` follow each symbolic link before a `..`, from the physical current folder, so `link/../r.json` names the folder above the link's target, where it meant `./r.json`, and the file written is the one checked; MODE-06 compares the same physical paths with the cli wrapper's mounts. A `-r` outside Git is read the same way, so `validate -r link/..` checks the folder above the link's target, where it checked the current folder. A `-c` whose folder is a file is `MODE-01: -c X names no file; …` (exit 3), and one that can't be read `MODE-01: -c X can't be read: <why>`. A `-c` in other letter case than the file system's, such as `PROCTOR/proctor.yaml` for `proctor/proctor.yaml` on a case-insensitive disk, is refused (`MODE-01: -c PROCTOR/proctor.yaml is proctor/proctor.yaml on disk; give -c proctor/proctor.yaml, …`), and `-r` in other letter case names the configuration as spelled on disk.
- `--help` prints no `(default [])` after a list flag. `mutants html` reads `Wrote N files (1 file page) to <--out as given>`, and discover counts one in the singular: `budget: 1 case a seed, …, shrink 1 run`, `table T: 1 case, …`, `… 1 more discard in the JSON report`. Duration flags take Proctor's grammar alone and give its own message: `--ready-timeout 5000000us` or `1µs` is refused with `--ready-timeout: "5000000us" isn't a duration with a unit (ms, s, m or h), such as 500ms, 10s or 1h30m`, `1.5` with `--ready-timeout: "1.5" has no unit; give a duration with a unit (ms, s, m or h), such as 1.5ms or 1.5s`, and `0.0` as `0` is, as not positive.
- `--json`: every refusal prints one document with `result`, `exit_code` and `errors`, the rule's ID first in each error where one applies; `diff --json`'s `result` is `compared`, never `passed`, and its `unparsed` list is gone, since a file that doesn't parse is a `not_analysed` weakening; an empty list is `[]`, not `null`, and a field a report doesn't have is left out, such as a file weakening's `scenario` and a local report's `drivers`, `tables`, `identity_check` and `received`; `version --features --json` is refused. A script that read the old forms reads the new ones ([Reports and exit codes](../reference/reports.md)).
- An interrupt during `prepare`, `up`, the readiness wait or `down` marks the scenarios not run NOT_RUN `aborted`, not `instance_not_started` or `environment_not_ready`, and the report `aborted: true`; `env up` reports one as `aborted: true` too.
- Durations everywhere, in specifications, driver policies (cli `timeout` and `grace`, database `timeout`, compose, lambda and cassandra settings), step `with` values (a fake's `for`, `delay` and `lifetimes`, browser `advance`, cli rpc `delay`), simulator settings files and duration flags, take `ms`, `s`, `m` and `h` only: `before_expiry` and `flush_wait` no longer take Go's other units, `1500us`, `1ns`, `.5s`, `+1s` and a bare `0` are refused, and `budget.wall` is at most `24h`. A plain positive number without a unit gets `"5" has no unit; give a duration with a unit (ms, s, m or h), such as 5ms or 5s`, and any other refused text `isn't a duration with a unit (ms, s, m or h), such as 500ms, 10s or 1h30m`; a driver's refused policy duration reads `<key>: <that message>`, such as `timeout: "soon" isn't a duration …`, in the cli, compose, sqlite, mysql, mongodb, postgres, cassandra, lambda, browser and fake drivers.
- Durations are shown in the same grammar, never Go's (feature `durations.shown`): `1h`, `10m`, `1m30s`, `1.5s`, `250ms`, not `1h0m0s` or `10m0s`, in messages and the terminal, the drivers' and simulators' messages, `--help`'s defaults (`(default 45m)`), `proctor diff`'s weakenings (`time_limits.max_window 1m became 5m`), a fixture run's `before_expiry` in the report and a transcript's poll window; a duration from a file is shown exactly as it reads, such as `1m1.118s` where it read `1m1.1179999999999999s`, one under a millisecond in milliseconds with a fraction, such as `0.4ms` where it read `0ms`, elapsed times are rounded to the millisecond, and an environment script's line reads `up ok 349ms` where it read `up ok 0s`. `proctor diff` reads durations in the same grammar, so a step `timeout` changed to Go-only text such as `5000000us` is the weakening `step_timeout_longer` (`… but one side doesn't parse; read the file diff`), where it was an ordinary change.
- Validation refuses a `${` without its closing brace in a step's `with` (EXE-02).
- `report verdict --mode local` refuses a report whose working tree had uncommitted changes when it names a commit, and no verdict prints "the run's result is …" when a failed scenario, a violation or the selection already explains it, so a verdict's list of unmet conditions is shorter; `--received` refuses a folder that isn't empty in every run; a binding URL whose port is outside 1 to 65535 is refused when the driver starts (exit 3); `approve` without `--received` takes only this checkout's runs.
- Terminal output a script may match:
  - An official driver's line always names its kind, `<name> official <kind> <version>`, the name padded to the longest (feature `drivers.kind_always` replaces `drivers.kind_once`); the run summary's sampling line counts each pass once and the separate TIME-05 `Note:` line is gone.
  - `env up`, `env down` and `env status` start each instance line with `Instance: instance N (<name>);`, and `env up` labels the instance's folder `Folder:`. The instance's folder, its binding and the scripts' logs are named under `TMPDIR` as it was given, such as `/tmp/…`, not through every symbolic link resolved, such as `/private/tmp/…`, in the terminal and in the reports' `log` fields, the run and env reports' `instances.runs[].dir` and `logs`, `env status`'s `checkout`, the run report's `received`, `approve`'s `Received:` line and the missing-binding message, as `-r` folders and `proctor sims download`'s folder are.
  - Every command's `--help` is wrapped at 96 characters, its flags and command list included, and 18 commands' one-line summaries are shorter.
  - `proctor init` prints at most one line about `requires`, without release arithmetic.
  - `mutate --mutants` and `run --only` given an id that differs from a known one only in letter case suggest that one.
  - A step whose `retry.while` the act still matched reads `after 3 tries in 1.2s`; a missed `eventually` reads `within 2s (5 samples)`.
- Messages a script may match:
  - Counts read in real singular and plural forms, never `(s)` and never a plural for one: `proctor diff`'s `(1 assertion lost)` and its `--brief` count line (`1 weakening, 0 changed actions or expectations, 0 added steps, 1 protected file changed`), discover's summary and its `--json` `summary` and `inconclusive` (`0 counterexamples`, `ran 1 of 1 scenario with a fault`, `from seed 1`), mutate's baseline message, INT-09's `has 1 parent`, a list's `expected 1 element, got 2`, discovery's `1 case` and `after 1 run`, a fixture's `(1 step, …)`, a partial run's `1 of 1 scenario selected`, the app-log check's counts, `expect_one_of lists 0 expectations`, a transcript change's `29 lines removed and 25 added`, `4 lines added` or `1 line removed`, in the report's `transcript.lines_changed`, in `diff` and in `approve`, and words fitted to one or none: a filter `doesn't pick the 1 element of $.x` and `picks no element, since $.x is empty` where it said `picks none of the 1 element` or `none of the 0 elements`, `the one element the filter picks doesn't contain the expected text`, the app-log check's `the 1 line written during the scenario doesn't read as json … skipped it; it is under first_unparsed`, and an implication's `its if didn't match the 1 fact`.
  - Type errors name the key path and the value as given: `<path>: expected a mapping, got a number 3` where it read ``cannot unmarshal !!int `3` into map[string]interface {}``, also in a table's case, and a simulator's settings file gives `line N: expected a mapping, got a number 3` where it ended `got a number 3 {}`; `expected a whole number, got true` where it read `got true or false true`, `expected text, got true; quote it` where it read `got true (true or false); quote it`, and a table dimension's `has true, unquoted` or `has the number 2`.
  - Messages say `folder`, `file` and `symbolic link` where they said `directory`, `regular file`, `symlink`, `tree` or `blob`, such as INT-13's `should be a folder holding protected inputs`, and start with the command's name.
  - MODE-01 for a `-c` without a folder reads `--config "proctor.yaml" has no folder in its path, but proctor.yaml must sit inside a protected folder of its own`, and the working-tree refusals of `-c` start with the rule, such as `MODE-01: -c proctor names a folder, not a file`.
  - ENV-02 reads `--instances 3 is too many: <config> allows 2 instances of this project up at once on this machine (environment.instances.max, 1 when it isn't set); give at most 2, or, once each instance's up script gives it its own state, such as its own host ports, container names and database, raise instances.max`, for local and authoritative `run --instances` (where `<config>` is `the base commit's proctor.yaml`) as for `env up`, and DSC-07 the same way: `… but <config> allows 1 instance of this project up at once on this machine (…); once …, raise instances.max to at least 2`; ENV-08 points at `docs/guides/environments.md`, not at `proctor init`.
  - INT-15 quotes a value of the wrong kind whole and names the key it belongs to, or only the line where that is ambiguous; a one-step table's shared `with` or `expect` mistake, and TBL-05, are reported once, at the table's place, starting `table T case X …` or `tables[N] case X …`, without the scenario id.
  - `proctor-sim`'s settings-file errors quote what they got as `got text that starts with "…"`, and a short text whole.
  - A driver that didn't answer names the request in words, such as `the driver didn't answer its "close" request` and `unreadable result of the "hello" request`.
  - EXE-07 and EXE-09 show an act's targets as written, such as `${run.id}`, not `{}`; a mutants file's decoding errors name `mutants[N]`.
- `proctor diff`'s `detects_proctor` leaves out Markdown files at the repository's top level and under `docs/`, and an `assertion_removed` on `$.stdout_text`, `$.stderr_text` or `$.body_text` names what the step now asserts on the same output read as JSON.
- `proctor diff` counts other weakenings, so a workflow that counts or gates on them sees other numbers. In a verification step, a removed `equal` on `$.stdout_text`, `$.stderr_text` or `$.body_text` whose step now has an `equal` that takes no value saved from an earlier answer on the whole of the same output read as JSON, `$.stdout_json`, `$.stdout_jsonl` (and the same for stderr) or `$.body`, is listed with the other changes as replaced, not as `assertion_removed` (feature `diff.same_output_equal`); and a removed `excludes`, `keys`, `length`, `unordered`, `any`, `none` or `count`, or a `contains` whose text holds a reference, that an `equal` on a value holding its path now checks is listed with the other changes as covered by that `equal`, where it was `assertion_removed`, or `assertion_weakened` when the `equal` is on its own path. In a `never` step it stays one `assertion_weakened`, which now names the matcher that became the `equal` where it named the added `equal` ([`proctor diff`](../reference/diff.md)).
- Exit codes and reports when `--report` can't be written at the end: an authoritative run, as a local one, keeps the exit code of a run that didn't pass, such as 4 for an integrity violation, and turns only a pass into 2, where an authoritative run always exited 2; with `--json`, both print the report on stdout with why in `errors`, where an authoritative run printed nothing. The terminal keeps the command's own `RESULT` line, with its selection and system notes, and changes only its word and exit code when the exit code changes, such as `RESULT: ERROR (exit 2, local, non-authoritative; 1 of 3 scenarios selected)`.
- Report fields: a failed `any` that claims values of the elements gives the closest element as `actual`, not the whole list (feature `report.any_closest_actual`); a `count`, `any` or `none` on an empty list says `the list is empty`, and a failed `any` on a list of one element says `the 1 element doesn't have these values` (or `isn't this value`), where both said `none of the N elements`.
- `validate`'s terminal output: a driver explanation several steps share is printed once, with the steps listed, and the checks a file that can't be read holds back are named once, in one `Note:` after the findings; a finding names the path of keys and indexes, such as `scenarios[0].steps[0].expect`.
- `discover`: a campaign stopped before any part ran, by `prepare`, `up`, the reference's `up`, the drivers' first start or its readiness, or an interrupt during them, reports `no part ran: <why>` with the stop as the only entry of `inconclusive`; the terminal prints the stop once, as `Stopped:`, not again as `INCONCLUSIVE`, and labels the scripts' lines `Up:` and `Down:` (the reference's `up:` and `down:`), where both read `Script:`. A fault whose control run didn't run is reported as not tried, and the faults' count line reads `faults: N planned: …`.
- Labels a script may match: an instance's problem is labelled `INVALID` or `INTEGRITY` when that is its exit code, not `ERROR`; an authoritative run's own failures, such as a report that couldn't be written, are labelled `ERROR` whatever its exit code; a rehearsal's header reads `Repository:      skipped (rehearsal)` where it read `-`, and `Workflow change:` where it read `Workflow changed:`.
- Runs, `env up`, `env down` and `env status` take and probe instance numbers under one lock per project, `slots.lock` in `$TMPDIR/proctor-instances/<name>/`, so a probe never makes a run see a number as held.
- A run that takes instance numbers removes the state under `$TMPDIR/proctor-instances/<project>/checkouts/` of a checkout that no longer exists, unless an instance kept up names it ([Environments](environments.md)). Folders there written before 0.25 hold no record of their checkout and are kept: delete those whose checkout is gone by hand.

## 0.23 to 0.24

- An authoritative run whose tested commit adds a lint, type-check or static-analysis suppression outside the protected paths stops (exit 4, INT-26) until a code owner approves the head and the run gets `--approved-head`. A workflow without an approval job adds one ([Approval from GitHub](ci-github.md#approval-from-github)).
- `report verdict` needs `trust.suppressions_added`: write the report and run the verdict with the same release.
- Discovery reports drop `generator.version`, and generated cases differ from 0.23's for the same seed: run the campaign again and save its new seeds and counterexamples.
- A table cell ending in `$` no longer joins the next cell into a reference: write a reference in one cell.

## 0.22 to 0.23

- A key that takes text refuses a number, `true`, `null`, a date or empty text (INT-15): quote such a value (`id: "7"`), and remove a key rather than giving it `""`. A whole-number field refuses a fraction or `null`.
- `project` is required and must hold an ASCII letter or digit (ENV-01). Instance names, and the Compose projects and folders a script builds from them, start with it.
- `proctor diff` reports more weakenings: `suppression_added`, `git_settings_changed`, an expected `$.status` moved from 400–599 to 200–299, and a `never` step's narrowed assertions.
- A mutant edit without `replace` deletes `find`, and one whose `replace` is empty text is refused (MUT-01): leave `replace` out to delete.

## 0.21 to 0.22

- A claim through a filter on a list a driver cut (`overflow: true`) fails, except `any`, `present` and `contains` with `some`. Narrow the read so the list isn't cut, or claim with `any` or `contains` `some`.

## 0.20 to 0.21

- A cli `observe` step whose claims a run that prints nothing already meets is refused (EXE-03): claim what the command's own output shows ([CLI checks](../reference/drivers/programs.md#cli-checks)).
- `cli.run` and `cli.output` report `cpu_user_ms`, `cpu_system_ms` and `max_rss_kib` on the host: scrub them in `transcripts.scrub` and approve transcripts that hold a cli step's result again.
- Terminal mode sends keys in the encoding the program asked for, such as the kitty keyboard protocol.
- The run summary says a pass "relied on sampling".

## 0.19 to 0.20

- A JSON report keeps the first 64 KiB of an assertion's `expected` or `actual` longer than that, with its full length in `expected_cut` or `actual_cut`.
- Values print `<`, `>` and `&` as they are, not as `\u003c`, `\u003e` and `\u0026`.

## 0.18 to 0.19

- Below an entry a fake cut, `equal`, `differs` and `excludes` on a list marked `<list>_truncated: true`, and claims through `[*]`, a filter or a negative index there, fail. A negative index on a list a driver left elements out of (`overflow: true`) fails too: claim by an index from the start.
- `desktop.text` counts a node it couldn't read as making the tree incomplete (`overflow: true`), and looks further for `focused`.

## 0.17 to 0.18

- A fake read no longer sets `overflow` for a cut entry; claims that a cut part could change fail. Fields renamed: the mail sim's `body_truncated` is `text_truncated` and `html_truncated`, an attachment's and a ws message's `truncated` is `text_truncated`, and `sqs.peek`'s and `desktop.text`'s `truncated` is `overflow`, with `overflow_reason`.
- A fake `where` path with a negative index is refused (FAKE-01).

## 0.16 to 0.17

- A retried cleanup that still matches `retry.while` when `within` runs out fails (EXE-15 refuses a retry whose every accepted answer matches `while`).
- EXE-03 judges a claim on a path `equal` fixes against that value, EXE-13 reads paths in one spelling in `expect_one_of`, `retry.while`, invariants and fixtures, TIME-14 no longer counts a lower bound on a `_ms` fact as waiting, and an invariant can't use `retry` or `expect_one_of` (INV-01).
- `ci approval` gives MODE-01 (exit 3) for a `-c` at the root or not in clean form.

## 0.15 to 0.16

- `proctor-sandbox` and the cli `container` proof refuse a mount that holds Docker's socket or a place Docker's clients find one, such as `/var/run`, `/run/user` or Docker Desktop's `~/.docker/run`: mount only the folders the commands need.

## 0.14 to 0.15

- Instance names and folders hold the instance's number in two digits: `PROCTOR_INSTANCE_NAME` and `${instance.name}` are `<project>-01`, and the folders `$TMPDIR/proctor-instances/<project>/01/`. A script that builds the name, such as `<project>-$PROCTOR_INSTANCE`, writes `<project>-$(printf %02d "$PROCTOR_INSTANCE")`, and a fallback for running it outside Proctor, such as `${PROCTOR_INSTANCE_NAME:-shop-1}`, names `shop-01`. `PROCTOR_INSTANCE` and `${instance.index}` stay plain numbers.
- Only scenarios in placed files and fixtures change their `${run.id}`: a placed scenario's is `<run>i<NN>-<scenario>` on any number of instances, one included, and a fixture's `<run>i<NN>-fixtures`. An expectation of the old form, such as `i1-F-001`, writes `i01-F-001`, and a transcript whose response counts the run id needs approving again.
- Take down every environment kept up with `env up` with 0.14 first: 0.15 looks only in two-digit folders. Instance folders with one-digit names, such as `$TMPDIR/proctor-instances/<project>/1/`, are left from releases before 0.15; delete them while no Proctor run or kept-up environment of that project is going.
- A scenario or table case with the id `fixtures` is refused (INT-02), and `proctor diff` reports `step_reordered`, a longer `timeout`, `wait` or `repeat` on the step an assertion moved to, and `not_analysed` for a repeated id.

## 0.13 to 0.14

- `desktop.keys` refuses a key that isn't an X keysym name, such as `return` for `Return`, and a modifier the keymap has only on a shifted level, such as `meta` in Xvfb's.

## 0.12 to 0.13

- `run --authoritative` no longer takes `--binding`, `--env-file` or `--base-environment`: every authoritative run starts the base commit's environment, whose `up` writes the binding. Move the step that wrote the binding into `up`, pass the workflow's values with `--environment-var`, and drop the flags.
- `--timings` and `timings.json` are gone; instances take files from one queue, so which instance runs a file can change between runs. An instance that stops fails the run while the others go on.
- The report's `provenance.sha256.binding` moved to `instances.runs[].binding_sha256`.

## 0.11 to 0.12

- `diff`, `ci approval` and an authoritative run's protected-change count check `requires` on the head's `proctor.yaml` (INT-22).
- `mutate` exits 1, not 2, when a mutant survived before the run stopped: read the report's `stopped` field.

## 0.10 to 0.11

- EXE-07 ties a read through `contains` or `matches` only by a whole value the act sent, such as `contains: "note-${run.id}"`.

## 0.9 to 0.10

- In CODEOWNERS, a rule ending in `*` covers only the files directly in that folder, as on GitHub, and a `protected_paths` folder needs a trailing `/` (INT-13).
- `ci approval --label` counts a label only when it was added after the head's first run, and a team-owned file counts as approved only when the base branch's rulesets require code-owner review.
- An authoritative run refuses a cli `wrapper` mount that overlaps Proctor's `TMPDIR`, `--received`, `--report`, `HOME` or its cache (MODE-06): give Proctor a `TMPDIR` of its own outside every mount. `${instance.dir}` is out of reach of sandboxed commands there.
- `report verdict` refuses a malformed report.

## 0.8 to 0.9

- `requires.features` is gone: `requires.proctor` alone names the series, or the lowest release of it.
- `environment.name`, `environment.binding`, `parallel_safe`, `report.excerpt_bytes`, `time_limits.min_interval`, `time_limits.max_samples` and tables' `setup_from` are gone: move `environment.name` into `project`, have `up` write `$PROCTOR_INSTANCE_DIR/binding.yaml`, and give every table an `id`.
- Removed flags and commands: `--call-timeout`, `--timings REPORT`, `report verdict --run-id` and `--run-attempt` (use `--github`), `diff --fail-on-weakening`, `mutate --scenario-progress`, `proctor -v`, `logs normalize` and `mutants generate`.
- `proctor version --features` prints `name release` per line.

## 0.7 to 0.8

0.8 is the first series `requires.proctor` names: replace `">=0.7.0"` with `"0.8"`, delete every `version:` key from `proctor.yaml`, the manifest and specifications, move each repository driver to driver protocol version 2 ([Protocol upgrades](repository-drivers.md#protocol-upgrades)), and follow the [0.8.0 release notes](https://github.com/bezmoradi/proctor/releases/tag/v0.8.0), which list every edit, such as `waive: { EXE-07: <reason> }` for `no_state_check` and `official: fake` for the stub drivers.
