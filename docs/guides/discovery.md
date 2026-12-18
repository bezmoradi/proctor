# Discovering cases

`proctor discover` looks for cases your tables don't hold. It reads the [discovery campaign](../reference/discovery.md), generates rows for each table its `cases` names, from a domain for each column, runs them against the application from a copy of the working tree, and reports each row whose table's `expect` fails as a counterexample, shrunk to the simplest row that still fails the same way. It runs in local mode only and never changes a verdict: what it finds is a candidate row, and a code owner decides whether it goes into the table. It also runs the checks the campaign's `catalogue` names for each requirement, and reports a requirement nothing checked in the run ([Catalogue checks](#catalogue-checks)).

In short:

1. Make `up` build and start the copy it runs in, as for [mutation testing](mutation-testing.md#how-mutate-runs-the-environments-scripts).
2. Pick a table whose `expect` holds for every value you can describe as a domain ([Choosing domains](#choosing-domains)).
3. Write the campaign in `proctor/discovery.yaml`, name it as `discovery` in `proctor.yaml`, and run `proctor validate`.
4. Run `proctor discover`, and read the result ([Reading the result](#reading-the-result)).
5. Replay a counterexample, promote it, and have a code owner add the row ([Replaying and promoting](#replaying-and-promoting)).

```yaml
# proctor/specs/users.yaml
tables:
  - id: USR-T01
    name: a user with a name of 1 to 100 characters is created
    do: api.request
    with: { method: POST, path: /users, body: { name: "${row.name}" } }
    expect: { equal: { $.status: 201 } }
    columns: [case, name]
    rows:
      - [USR-T01-a, Ada]
      - [USR-T01-b, Grace Hopper]
```

```yaml
# proctor/proctor.yaml
discovery: discovery.yaml
```

```yaml
# proctor/discovery.yaml
version: 1
seeds: [1, 2, 3]
budget: { cases: 60, wall: 10m, shrink: 100 }
cases:
  - table: USR-T01
    domains:
      name: { text: { min: 1, max: 100, classes: [ascii, unicode, spaces] } }
    required: [name.max, name.unicode]
    max_discard: 0.2
```

## Choosing domains

A generated row gets the table's `expect` unchanged, so a row means something only when that `expect` holds for every value its domains can give. Choose domains that stay inside what the table claims: a domain of names the application must accept for a table that expects 201, and a separate table that expects 422, with its own campaign entry, for names it must refuse. A domain wider than the table's claim gives counterexamples that are the campaign's mistake, not the application's.

Each column but the first, which holds the case id, gets one domain. The values each kind gives first, in an order the seed shuffles, before random ones:

| Domain | Values tried first | Then |
|---|---|---|
| `int` | `min`, `max`, each of `boundaries` with the values one below and one above it inside the range, and the value nearest 0 in the range | values drawn evenly from `min` to `max` |
| `text` | the empty text when `min` is 0, texts of length `min`, `min`+1, `max` and `max`-1, each of one class, and a text of each listed class | texts of a random length, short more often than long, from a random mix of the listed classes |
| `enum` | each value in turn | values drawn evenly |
| `file` | a copy of `from` with one edit, and one with `edits` edits | a copy with 1 to `edits` edits |

A text class gives its characters: `ascii`, printable ASCII other than the space; `unicode`, characters of two, three and four bytes in UTF-8; `control`, C0 controls, DEL and C1 controls; `spaces`, a leading or trailing space, or only spaces. A row's text holds only characters of the classes the domain lists. A `file` domain's edits delete a key, set a value to a boundary or wrong-kind value (such as `""`, `-1`, `9223372036854775807`, `null`, `[]` or `{}`), or add an unknown key; the edited file is written into the copy, beside `from`, as `discover-<case>-<column>` with the same extension, and the cell holds its path relative to `proctor/`, as `from` is. A step names it as `"proctor/${row.<column>}"`.

`required` names the classes a run must exercise. A class counts once a row that hits it ran to a pass or a failure; a row that was discarded exercises nothing. `<column>.each` of an `enum` counts once every value has run.

## How a run goes

1. Proctor validates the working tree as `validate` does, and stops with its findings (exit 3 or 4) when anything is wrong, the campaign included.
2. It copies the files `git ls-files -co --exclude-standard` lists into a fresh folder under `$TMPDIR` and runs the environment's `prepare`, then `up` in the copy, with one [instance](environments.md#logs-numbers-and-what-is-left-running) number, as [mutate does](mutation-testing.md#how-mutate-runs-the-environments-scripts), but once for the whole run. `up` and `down` get the same variables, without `PROCTOR_MUTANT` and `PROCTOR_MUTANT_DIR`; their logs are `discover.up.log` and `discover.down.log` in the instance's folder.
3. It runs the catalogue's checks, when the campaign has a `catalogue` ([Catalogue checks](#catalogue-checks)). Then, for each seed, it generates `budget.cases` rows, split evenly between the campaign's tables, the first tables taking one more when it doesn't divide. Each row's case id is `gen-<seed>-<n>`, numbered across the tables of the seed. A row equal to one of the table's rows, or to an earlier generated one, is counted as a duplicate and not run.
4. It adds the rows to the table, in memory, 25 at a time, and runs the same checks `validate` runs on the changed specification, the drivers' own checks included. A row the checks refuse is discarded, with the finding as its reason; the others run through the table, its setup, cleanup and teardown included, as `proctor run --only` would run them.
5. A row whose table's `expect` FAILs is a counterexample. A row that ERRORs, isn't run, fails without a failing assertion of a step, has a cleanup that doesn't pass, or after which an environment invariant errors is discarded, never a counterexample. Rows that fail the same assertion (the same step, kind and path) of one table are one counterexample; the report lists the others under it.
6. It shrinks each counterexample, then runs `down`.

Rows come from a PCG generator seeded with the seed, the generator's version and the table's id, with whole-number arithmetic only, so the same campaign, seed and Proctor release give the same rows on every machine. The report's `generator` names the version and a SHA-256 of the campaign's `version`, `seeds`, `budget` and `cases`.

`budget.wall` limits the time from the end of `up` to the end of the last run; when it runs out, the run in progress stops, the rows not run are counted as `not_run`, and the result is inconclusive. Interrupting discover (SIGINT or SIGTERM) stops it the same way, and it still runs `down`.

## Shrinking

Shrinking tries simpler rows, one column at a time, and keeps one only when it fails the same assertion, the same step, kind and path, as the counterexample. Each try is a run with a fresh row through the table's cleanup, so the instance stays up. A try the checks refuse doesn't count against `budget.shrink`, the most runs a counterexample may take; a try already made isn't made again.

| Domain | Tries, in order |
|---|---|
| `int` | the value nearest 0 in the range, then halfway from the value towards it, a quarter of the way, and so on down to a step of 1 |
| `text` | the first `min` characters, with each ASCII character made `a` when the domain lists `ascii`; every ASCII character made `a`; the first half; each character made `a` in turn; each character removed in turn, never below `min` |
| `enum` | the first value |
| `file` | the file without each one of its edits in turn, never fewer than one |

Shrinking ends `minimal` when a whole round of tries keeps none, so no single try above makes the row simpler; `budget_spent` when `budget.shrink` ran out first; or `stopped`, with the reason, when `budget.wall` ran out, the run was interrupted, or an environment invariant errored after a try.

## Reading the result

| Exit | Result | When |
|---|---|---|
| 0 | `no_counterexample` | every requested row was generated, none failed, every catalogue entry was checked with no failed check, and the run was conclusive |
| 1 | `counterexample` | at least one counterexample, or a catalogue entry with a failed check, whatever else happened |
| 2 | `inconclusive` | no counterexample, and the run can't say the campaign was searched: `budget.wall` ran out; a table discarded more of its distinct generated rows than its `max_discard` allows; a table and seed ran no generated row to a pass or a failure, whatever `max_discard` says; a `required` class wasn't exercised; or a catalogue entry is drift |
| 2 | `error` | `prepare`, `up` or `down` failed, or the rows or the catalogue's checks couldn't run |
| 3, 4 | `invalid`, `integrity_violation` | as `validate`, or a refused flag or configuration |

A table without `max_discard` has no limit on its discards, but a seed of it whose every row was discarded is still inconclusive. The summary line says what was searched and nothing more, such as `found no counterexample in 58 generated cases that ran, from seeds 1, 2, 3`: no result is a claim of coverage or correctness. Each table lists, per seed, the rows requested, generated, duplicate, discarded, run (passed and failed) and not run, each `required` class as exercised or not, and its first discards with their reasons; `--json` and `--report` give every field ([The discover report](../reference/reports.md#the-discover-report)).

## Replaying and promoting

`--replay REPORT` runs again the rows of each counterexample a report of `proctor discover` holds, the original row and the shrunk one, exactly as the report captured them, files included, without generating anything; the seed only regenerates, the captured row is what replays. Each row `reproduces` when it fails the same assertion, `does_not_reproduce` when it passes or fails another one, or is `discarded` with the reason. Replay exits 1 when a shrunk row reproduces, 2 when a row was discarded, and 0 otherwise.

`--promote DIR` writes each counterexample's shrunk row, after a run or a replay, to `DIR/<case>.yaml`. `DIR` must be outside the repository, and new, which Proctor creates with mode 0700, or an empty folder of yours that only you can write; anything else is refused before the run starts (exit 3):

```yaml
specification: proctor/specs/users.yaml
table: USR-T01
rows:
  - [gen-2-17, aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa]
```

A file cell's file is written beside it as `<case>-<column>.<ext>`, and the report says where it goes under `proctor/`. Proctor then reads the file back and runs that row again through the table, without the generator, and reports whether it `reproduces`. A replay promotes only the counterexamples whose shrunk row reproduces.

A promoted row is a candidate: a code owner reads it, gives it a case id of the table's own, and pastes it under the table's `rows` when the application is meant to pass it, which keeps the failure in the suite until the application is fixed. Never change a table's `expect` to make a counterexample pass: a counterexample says the application and the agreed behaviour disagree, and only the people who own the agreement decide which one is wrong.

## Catalogue checks

A campaign's `catalogue` lists requirements in words, each with the scenarios, tables, table cases and environment invariants that check it ([Catalogue](../reference/discovery.md#catalogue)). `proctor validate` refuses an entry whose `checked_by` is empty, names a mutant, which is a defect a check must catch rather than a check, or names something no listed specification or `proctor.yaml` has (DSC-08). `proctor discover` then shows whether each requirement was checked in this run:

```yaml
catalogue:
  - id: P-01
    requirement: a user's name is at most 100 characters
    checked_by: [USR-T01, USR-005, users-clean]
```

1. Before any generated row, it runs every scenario and table case the catalogue names, and every case of each table it names, once, in one run in the copy, as `proctor run --only` would; a table means its rows in the specification, not generated ones. The environment invariants are checked around those scenarios, as in a run.
2. Each check is `passed`; `failed`, with the failing assertion and, for a table, its case; `discarded`, with the reason, when it ERRORed, failed without a failing assertion of a step, or after it an environment invariant errored or didn't hold, as a generated row would be; or `not_run`. A table passes only when every case passed. An invariant passes when the run checked it and it held each time; it fails when it didn't hold, before the first scenario or after one.
3. An entry with a failed check is a `counterexample` (exit 1): the requirement and what the application does disagree. An entry none of whose checks ran to a pass or a failure is `drift`, and the run is inconclusive (exit 2): nothing checked the requirement in this run. Otherwise it is `checked`.

A catalogue counterexample isn't shrunk, replayed or promoted: the check is already in a specification. `--replay` runs no catalogue check. The terminal prints each entry under `catalogue`, in capitals by its result, with a line for each check; the report's `catalogue` gives every field ([The discover report](../reference/reports.md#the-discover-report)). A campaign with only a `catalogue` needs no `seeds` or `budget`, and its run has no time limit but the drivers' and the scripts'.

### Writing a catalogue

An agent proposes entries and a code owner approves them, as for any change to `proctor/`:

1. The agent reads the requirements, such as the documentation and the issues, and writes one entry for each requirement a specification already checks, in the requirement's own words, with the checks that hold it.
2. It runs `proctor validate` and `proctor discover`, and gives the code owner each entry with its result, and each requirement it found that nothing checks yet.
3. The code owner approves the entries through the pull request. `proctor diff` lists a removed entry as `discovery_removed`, and a `checked_by` that lost a name or a changed `requirement` as `discovery_bound_narrowed`, both weakenings ([proctor diff kinds](../reference/diff.md#proctor-diff-kinds)).

## Flags

`proctor discover` takes `-r`, `-c`, `--json`, `--report FILE`, `--replay REPORT`, `--promote DIR`, `--up-timeout`, `--down-timeout`, `--ready-timeout`, `--drivers-in-images`, `--start-timeout` and `--no-progress` ([Commands](../reference/cli.md#commands-and-flags)). It is refused when `CI` or `GITHUB_ACTIONS` is set, with `--authoritative`, and without `discovery` or `environment` in `proctor.yaml` (exit 3). As each batch of 25 rows finishes, and as each counterexample is shrunk, replayed or promoted, it writes one line on stderr; `--no-progress` writes none.
