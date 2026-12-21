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

- `environment.instances.max` caps the instances of one project alive at once on the machine: those kept up with `proctor env up`, those runs hold, and the copies of `mutate` and `discover`. A run or `env up` that would need a number above it is refused (exit 3, ENV-02), naming what holds the others. A project whose suites run side by side, such as two checkouts or a run beside a kept-up instance, with `max: 1`, raises it. A `differential` discovery needs `max` of at least 2 (DSC-07).
- Without `-c`, a command reads the nearest `proctor/proctor.yaml` from the current folder, or the folder `-r` names, up to the repository's top level, not the top level's. Run from the top level, or give `-c`, where a subfolder has a `proctor/` folder of its own. Without `-c`, `diff`, `run --authoritative` and `ci approval` are refused (exit 3, MODE-01) when the nearest one differs in the base commit or the head, such as when the change removes a subfolder's suite: a CI job run from a subfolder gives `-c`.
- A flag given an empty value, a list with an empty item, such as `--only a,,b`, or a duration that isn't positive is refused (exit 3), and so is an empty argument. A script that passed `--only ""` to mean every scenario leaves the flag out.
- `proctor diff --base X` alone compares with `HEAD`. Its refusals read `proctor diff: <RULE>: <message>` on every path.
- Rule IDs and exit codes: a commit the repository lacks is INT-08 everywhere; a `-c` that isn't a clean path from the top level, or names nothing inside a folder, is MODE-01 (exit 3) in every command, where `diff` gave INT-08 or INT-01 (exit 4); `ci approval` without `GITHUB_TOKEN` or `GITHUB_REPOSITORY`, or with a `GITHUB_REPOSITORY` that isn't `owner/name`, is MODE-07 (exit 3), where it was INT-23 (exit 2); an `official` name that isn't an official driver, and a repository driver without `image` under `--drivers-in-images`, are INT-12 (exit 3) from `validate`, where they failed when the driver started (exit 2); `proctor help` given a name that is no command, such as `proctor help foo`, exits 3, where it exited 0; `diff -r` beside `--base-dir` or `--head-dir` is refused.
- `--report` inside the protected paths, the configuration's folder, a `protected_paths` entry, `.github/`, a `CODEOWNERS` file or `.gitattributes`, `.gitmodules` or `.lfsconfig`, is refused before anything starts (exit 3), also when another refusal comes first, decided by the folders the path reaches, whatever its letter case; a part of the path that doesn't exist yet is compared without letter case, so `--report Codeowners` is refused too. A command refused before Proctor knows its configuration's folder, such as for a `-c` that isn't a clean path, writes no `--report`.
- `--json`: every refusal prints one document with `result`, `exit_code` and `errors`, the rule's ID first in each error where one applies; `diff --json`'s `result` is `compared`, never `passed`, and its `unparsed` list is gone, since a file that doesn't parse is a `not_analysed` weakening; an empty list is `[]`, not `null`, and a field a report doesn't have is left out, such as a file weakening's `scenario` and a local report's `drivers`, `tables`, `identity_check` and `received`; `version --features --json` is refused. A script that read the old forms reads the new ones ([Reports and exit codes](../reference/reports.md)).
- An interrupt during `prepare`, `up`, the readiness wait or `down` marks the scenarios not run NOT_RUN `aborted`, not `instance_not_started` or `environment_not_ready`, and the report `aborted: true`; `env up` reports one as `aborted: true` too.
- Durations everywhere take `ms`, `s`, `m` and `h` only: `before_expiry` and `flush_wait` no longer take Go's other units, such as `us`, and `budget.wall` is at most `24h`.
- Validation refuses a `${` without its closing brace in a step's `with` (EXE-02).
- `report verdict --mode local` refuses a report whose working tree had uncommitted changes when it names a commit; `--received` refuses a folder that isn't empty in every run; a binding URL whose port is outside 1 to 65535 is refused when the driver starts (exit 3); `approve` without `--received` takes only this checkout's runs.
- Terminal output a script may match: an official driver's line always names its kind, `<name> official <kind> <version>`, the name padded to the longest (feature `drivers.kind_always` replaces `drivers.kind_once`); the run summary's sampling line counts each pass once and the separate TIME-05 `Note:` line is gone; `env up`, `env down` and `env status` start each instance line with `Instance: instance N (<name>);`, and `env up` labels the instance's folder `Folder:`; messages say folder, not directory, and start with the command's name.
- Durations in driver policies (cli `timeout` and `grace`, database `timeout`, compose, lambda and cassandra settings), in step `with` values (a fake's `for`, `delay` and `lifetimes`, browser `advance`, cli rpc `delay`), in simulator settings files and in duration flags take `ms`, `s`, `m` and `h` only, as specifications do: `1500us`, `1ns`, `.5s`, `+1s` and a bare `0` are refused.
- Counts read in real singular and plural forms, never `(s)`: `proctor diff`'s `(1 assertion lost)` and its `--brief` count line (`1 weakening, 0 changed actions or expectations, 0 added steps, 1 protected file changed`), discover's summary and its `--json` `summary` and `inconclusive` (`0 counterexamples`, `ran 1 of 1 scenario with a fault`, `from seed 1`), and mutate's baseline message. A transcript change reads `29 lines removed and 25 added`, `4 lines added` or `1 line removed`, in the report's `transcript.lines_changed`, in `diff` and in `approve`.
- Messages say `folder`, `file` and `symbolic link` where they said `directory`, `regular file`, `symlink`, `tree` or `blob`, such as INT-13's `should be a folder holding protected inputs`.
- `proctor diff`'s `detects_proctor` leaves out Markdown files at the repository's top level and under `docs/`, and an `assertion_removed` on `$.stdout_text`, `$.stderr_text` or `$.body_text` names what the step now asserts on the same output read as JSON.
- `proctor diff` counts other weakenings, so a workflow that counts or gates on them sees other numbers. In a verification step, a removed `equal` on `$.stdout_text`, `$.stderr_text` or `$.body_text` whose step now has an `equal` that takes no value saved from an earlier answer on the whole of the same output read as JSON, `$.stdout_json`, `$.stdout_jsonl` (and the same for stderr) or `$.body`, is listed with the other changes as replaced, not as `assertion_removed` (feature `diff.same_output_equal`); and a removed `excludes`, `keys`, `length`, `unordered`, `any`, `none` or `count`, or a `contains` whose text holds a reference, that an `equal` on a value holding its path now checks is listed with the other changes as covered by that `equal`, where it was `assertion_removed`, or `assertion_weakened` when the `equal` is on its own path. In a `never` step it stays one `assertion_weakened`, which now names the matcher that became the `equal` where it named the added `equal` ([`proctor diff`](../reference/diff.md)).
- Exit codes and reports when `--report` can't be written at the end: an authoritative run, as a local one, keeps the exit code of a run that didn't pass, such as 4 for an integrity violation, and turns only a pass into 2, where an authoritative run always exited 2; with `--json`, both print the report on stdout with why in `errors`, where an authoritative run printed nothing. The terminal keeps the command's own `RESULT` line, with its selection and system notes, and changes only its word and exit code when the exit code changes, such as `RESULT: ERROR (exit 2, local, non-authoritative; 1 of 3 scenarios selected)`.
- Report fields: a failed `any` that claims values of the elements gives the closest element as `actual`, not the whole list (feature `report.any_closest_actual`); a `count`, `any` or `none` on an empty list says `the list is empty`, and a failed `any` on a list of one element says `the 1 element doesn't have these values` (or `isn't this value`), where both said `none of the N elements`.
- `validate`'s terminal output: a driver explanation several steps share is printed once, with the steps listed, and the checks a file that can't be read holds back are named once, in one `Note:` after the findings; a finding names the path of keys and indexes, such as `scenarios[0].steps[0].expect`.
- `discover`: a campaign stopped before any part ran, by `prepare`, `up`, the reference's `up`, the drivers' first start or its readiness, or an interrupt during them, reports `no part ran: <why>` with the stop as the only entry of `inconclusive`; the terminal prints the stop once, as `Stopped:`, not again as `INCONCLUSIVE`, and labels the scripts' lines `Up:` and `Down:` (the reference's `up:` and `down:`), where both read `Script:`. A fault whose control run didn't run is reported as not tried, and the faults' count line reads `faults: N planned: …`.
- Labels a script may match: an instance's problem is labelled `INVALID` or `INTEGRITY` when that is its exit code, not `ERROR`; an authoritative run's own failures, such as a report that couldn't be written, are labelled `ERROR` whatever its exit code; a rehearsal's header reads `Repository:      skipped (rehearsal)` where it read `-`, and `Workflow change:` where it read `Workflow changed:`.
- `proctor-sim otel` and `proctor-sim ses` refuse an argument (exit 2), as the other modes do, where they ignored it.
- `proctor completion` alone prints its help on stderr and exits 3, as the other commands that only group commands do, where it exited 0, and `proctor help` lists it ([`proctor completion`](../reference/cli.md)).
- `env status` exits 2, with why on stderr, when it can't tell whether a run holds an instance's number, where it said nothing. Runs, `env up`, `env down` and `env status` take and probe instance numbers under one lock per project, `slots.lock` in `$TMPDIR/proctor-instances/<name>/`, so a probe never makes a run see a number as held.
- Counts read in real singular and plural forms in the messages that still lacked them, such as INT-09's `has 1 parent`, a list's `expected 1 element, got 2`, discovery's `1 case` and `after 1 run`, a fixture's `(1 step, …)`, and a partial run's `1 of 1 scenario selected`.
- EXE-07 and EXE-09 messages show an act's targets as written, such as `${run.id}`, not `{}`; a mutants file's decoding errors name `mutants[N]`.
- `proctor-sim` refuses a bad, unknown or valueless flag in one line naming the flag and what it takes (exit 2), and `proctor-sim MODE -h` prints the mode's flags on standard output.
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
