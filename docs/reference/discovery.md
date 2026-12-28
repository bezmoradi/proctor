# Discovery campaigns

A discovery campaign says what `proctor discover` looks for beyond the cases the specifications already hold: generated table cases, invariants checked after every step, implications, sequences of steps, faults, expectations that check nothing, and a comparison with a reference. It lives in a file of its own under `proctor/`, outside the folders of the environment scripts, which `discovery` in `proctor.yaml` names, so it is protected like the specifications:

```yaml
# proctor/proctor.yaml
discovery: discovery.yaml
```

`proctor discover` reads the file; it never changes a verdict, and what it finds comes back as candidate rows and scenarios for a code owner to add. `proctor validate` checks the file whenever `proctor.yaml` names it, and refuses every problem with exit 3 (DSC-01 to DSC-10, [Rules](rules.md#discovery-campaigns-dsc)). The file is exempt from INT-05, like the dimensions file.

`proctor diff` compares the campaign on both sides and lists what checks less as weakenings: `discovery_removed`, `discovery_bound_narrowed`, `discovery_budget_lowered` and `discovery_seed_removed`; seeds replaced without the list getting shorter are `discovery_seed_replaced`, a change that still needs approval but isn't a weakening ([proctor diff kinds](diff.md#proctor-diff-kinds)).

## The file

```yaml
version: 1
seeds: [1, 2, 3]
budget: { cases: 200, wall: 20m, shrink: 100 }
cases:
  - table: USR-T01
    domains:
      name: { text: { min: 0, max: 120, classes: [ascii, unicode, control, spaces] } }
      age: { int: { min: -5, max: 200, boundaries: [0, 17, 18, 120, 121] } }
      kind: { enum: { values: [a, b, c] } }
      cfg: { file: { from: environments/fixtures/app.yaml, edits: 3 } }
    required: [name.empty, age.boundaries]
    max_discard: 0.2
checkpoints: [USR-002]
implications:
  - id: refund-once
    on: USR-T02
    if: { $.body.status: refunded }
    then: { equal: { $.body.refund_count: 1 } }
sequences:
  - id: user-lifecycle
    from: USR-SEQ
    operations: [create, rename]
    length: { min: 2, max: 8 }
faults:
  - id: upstream-503
    driver: payments
    fail: { route: "*", status: 503 }
    scenarios: [PAY-001]
    expect: pass
expectations: [USR-001]
differential:
  reference: { environment_var: { APP_IMAGE: ref } }
  compare: [$.status, $.body]
  cases: [USR-T01]
catalogue:
  - id: P-01
    requirement: a user's name is at most 100 characters
    checked_by: [USR-T01, USR-005]
```

The file is strict YAML, as the specifications are: a key the format doesn't take, a value of the wrong kind, a key with no value, a number or `true` where text goes, a number with a fraction, such as `30.5` or `1.0`, where a whole number goes, and empty text for a key the format names are refused (an `environment_var` value may be empty). It must give `version` and at least one of `cases`, `checkpoints`, `implications`, `sequences`, `faults`, `expectations`, `differential` and `catalogue`; a list given must hold at least one entry. Each of `cases`, `checkpoints`, `implications`, `sequences`, `faults`, `expectations`, `differential` and `catalogue` is a feature of its own ([Features](features.md)), so `validate` counts it toward the lowest release it names.

A name the file gives is looked up in the specifications the manifest lists: a scenario by its id (a table's case is a scenario, named by its case id), a table by its id. While a listed specification can't be read whole (INT-15), the names aren't looked up, since a missing one may be in the part that wasn't read.

## Keys

| Key | What it holds | Limits |
|---|---|---|
| `version` | The format's version | `1`; required |
| `seeds` | The seeds generation starts from; a seed gives the same rows and sequences every time only while the campaign, the tables and templates it names (their columns, rows and steps), the files its `file` domains start `from` and the Proctor release stay the same | 1 to 16 distinct whole numbers, each 1 to 9223372036854775807; required with `cases`, `sequences` or `differential`, refused without them |
| `budget` | `cases`, the most generated cases to run for each seed, for `cases` and for `sequences` each (when a table's or an entry's possible cases all fit its share over every seed, [each runs once](../guides/discovery.md#every-possible-case)); `wall`, the longest the campaign may take; `shrink`, the most runs spent shrinking each counterexample | All three required: `cases` 1 to 10000, `wall` a [duration](specifications.md#durations) from `1s` to `24h`, `shrink` 0 for no shrinking, or 7 to 10000, since up to 6 of these runs only [run the counterexample again](../guides/discovery.md#shrinking); required with `seeds`; refused without `cases`, `sequences` or `differential` |
| `cases` | Tables whose cases are generated, one entry per table | See [Cases](#cases) |
| `checkpoints` | Scenarios whose environment invariants are checked after each prefix of their steps, the first k steps followed by the scenario's cleanup, not only after the whole scenario | Distinct scenario ids, not tables |
| `implications` | Claims that must hold on a step's fact whenever a condition on it holds | See [Implications](#implications) |
| `sequences` | Scenarios made of a template scenario's steps in generated orders | See [Sequences](#sequences) |
| `faults` | A fake's fault added to named scenarios, one fault at a time | See [Faults](#faults) |
| `expectations` | Scenarios whose steps' expectations are each changed slightly, one at a time, to find those under which the scenario still passes | Distinct scenario ids, not tables or their cases, since a table case's expectations are its table's, shared by every row |
| `differential` | Generated cases run against the application and a reference, and their facts compared | See [Differential](#differential) |
| `catalogue` | Requirements in words, each with what checks it | See [Catalogue](#catalogue) |

### Cases

| Key | What it holds | Limits |
|---|---|---|
| `table` | The id of a table in a listed specification | Required; each table once |
| `domains` | One domain for each of the table's columns but the first, which holds the case id: exactly one of `text`, `int`, `enum`, `file` and `list` | Required; every such column, and no other |
| `required` | The classes a run must exercise, from those the domains declare | Optional; each declared, none twice |
| `max_discard` | The most of the distinct generated cases, as a fraction, that the checks may refuse ([discarded](../guides/discovery.md#how-a-run-goes)) before the run is inconclusive | Optional; a number from 0 to 1. Without it there is no limit, but a seed whose every generated case was discarded is inconclusive whatever `max_discard` says, and so is a run with one case that ran and gave neither a pass nor a failure ([unjudged](../guides/discovery.md#reading-the-result)) |

| Domain | Fields | Limits | Classes it declares |
|---|---|---|---|
| `text` | `min` and `max`, the length in characters; `classes`, the kinds of character: `ascii`, `unicode`, `control`, `spaces` | All required; lengths 0 to 1048576, `min` at most `max`; `classes` not empty, none twice | `<column>.empty` (only when `min` is 0), `<column>.min`, `<column>.max`, and `<column>.<class>` for each class listed |
| `int` | `min` and `max`; optional `boundaries`, values worth trying; the value is a number, or text when every row of the table holds the column as text ([Choosing domains](../guides/discovery.md#choosing-domains)) | `min` and `max` required, whole numbers, `min` at most `max`; `boundaries` distinct and between them | `<column>.min`, `<column>.max`, and `<column>.boundaries` when `boundaries` is given |
| `enum` | `values`, the values a cell may hold | 1 to 1000 single values, compared as cells are (`7` and `"7"` differ), none twice, none holding `${row...}` | `<column>.each` |
| `file` | `from`, a YAML file the cell's file starts from; `edits`, the most small edits made to it for one case | `from` a clean path relative to `proctor/` under `environments/`, there and parsing as YAML; `edits` 1 to 10 | `<column>.edited` |
| `list` | `of`, the domain of each item, `text`, `int` or `enum`; `min` and `max`, the number of items; the value is a list, or its JSON text, such as `"[0,3]"`, when every row of the table holds the column as text | All required; `min` and `max` 0 to 1000, `min` at most `max`; `of` checked as its own kind | `<column>.empty` (only when `min` is 0), `<column>.min`, `<column>.max`, `<column>.duplicates` |

### Implications

| Key | What it holds | Limits |
|---|---|---|
| `id` | The entry's id | Required, unique among implications; a scenario id's form |
| `on` | The scenario or table whose steps it is checked on | Required |
| `if` | Paths into a step's fact and the values that make the implication apply | Required; a non-empty mapping, each path starting `$.`, each value a single value (`null` included) without `${...}` |
| `then` | What must hold when `if` holds, written as a step's `expect` | Required; at least one claim, the checks a step's `expect` gets, and no `${...}`, since an implication is checked outside the scenario's saved values |

### Sequences

| Key | What it holds | Limits |
|---|---|---|
| `id` | The entry's id | Required, unique among sequences; a scenario id's form |
| `from` | The template scenario | Required; a scenario with a `cleanup`, not a table |
| `operations` | The template's steps a sequence is made of, by id | 1 to 50 distinct ids of the scenario's `steps` |
| `length` | `min` and `max`, the fewest and most steps in a sequence | Required; `1 <= min <= max <= 50` |
| `arguments` | For an operation, each argument's name and the path in its step's `with` whose value the argument replaces, such as `{ key: "$.args[0]" }` | Optional; keyed by operations; each name a word of letters, digits and `_` with a domain in `domains`; each path starts `$.`, names one value the step's `with` already holds, a single value, not a list or mapping, and is named once per operation |
| `domains` | Each argument's domain, `text`, `int` or `enum`, as in `cases` | Required with `arguments`, one for each name `arguments` uses, and no other; no `file` |
| `must_see` | Outcomes that must come up at least once in the entry's sequences, each `on`, the operation, and `if`, paths into its fact and the values they equal; one that never came up makes the run inconclusive ([Outcomes that must come up](../guides/discovery.md#outcomes-that-must-come-up)) | Optional; a non-empty list; `on` one of `operations`; `if` as an [implication's](#implications); none twice |
| `model` | A map of keys to values that `writes`, `deletes` and `reads`, each listing operations, keep, from which each read's expectation is written ([Sequences](../guides/discovery.md#sequences)) | Optional; needs `arguments`, at least one write and one read, and each operation in one role; a write needs the arguments `key` and `value`, a delete and a read `key`; `reads` gives each read its `fact`, the path of the value it reads, and `absent`, that value when no write gave the key one, which may be `null`; a read's step uses `expect`, not `expect_one_of` |
| `model` with `states` | The states of a thing, `states`; the one it is in at first, `start`; under `moves`, for each operation that changes it, the state each state changes to, or `refused`; the answer to a refused move, `refused`; and `reads`, which show the state ([States and forbidden moves](../guides/discovery.md#states-and-forbidden-moves)) | In place of `writes` and `deletes`; all but `refused` required; no state is named `refused`, and moves lead to each one from `start`; each move says something for every state, and its step has no `save`, `as`, `repeat`, `retry`, `eventually`, `consistently` or `never`; `refused` is written as a step's `expect`, without `${...}`, and required exactly when a move is refused; a read has its `fact` and no `absent`; every move and read has the argument `key`, or none; `length.max` is enough to reach each state, try a move and read |

### Faults

| Key | What it holds | Limits |
|---|---|---|
| `id` | The entry's id | Required, unique among faults; a scenario id's form |
| `driver` | The fake that makes the fault | Required; a driver `proctor.yaml` declares with `official: fake` |
| `fail` or `respond` | The arguments of the fake's `fail` or `respond` step ([Fakes](drivers/fakes.md#faults-and-answers)) | Exactly one, a non-empty mapping; the fake's own checks refuse wrong arguments when `proctor discover` runs the step, which discards that fault's runs |
| `scenarios` | The scenarios, or table cases, the fault is added to | 1 to 100 distinct scenarios |
| `expect` | `pass`, when each scenario must still pass with the fault, or `fail`, when it must fail as it declares; either is judged only for a scenario that passes without the fault and a run in which the fault fired ([Faults](../guides/discovery.md#faults)) | Required |

### Differential

| Key | What it holds | Limits |
|---|---|---|
| `reference.environment_var` | The environment variables that start the reference instead of the application | Required; names of capital letters, digits and `_`, not starting with a digit, and not starting `PROCTOR_`, since Proctor sets those for each instance |
| `compare` | Paths into each step's fact compared between the two | 1 to 50 distinct paths starting `$.` |
| `cases` | Tables whose generated cases run against both | Required; distinct table ids, each with an entry in `cases` |

### Catalogue

| Key | What it holds | Limits |
|---|---|---|
| `id` | The entry's id | Required, unique in the catalogue; a scenario id's form |
| `requirement` | The requirement in words | Required, not blank |
| `checked_by` | What checks it: scenarios, tables, table cases (`<table>/<case>`) and environment invariants, by id; never a mutant, which is a defect a check must catch, not a check | Required, not empty, none twice, each one that exists; `proctor discover` reports an entry as checked only when every one of them ran to a pass, as partly checked when only some did, and as drift when none ran to a pass or a failure |

## How proctor discover runs it

`proctor discover` runs every key of the campaign, in local mode only, against the application from a copy of the working tree, in this order: the catalogue's checks, the checkpoints, the scenarios and tables implications name that nothing ran yet, the sequences, the generated rows of `cases`, the scenarios with a fault, the scenarios with each expectation changed, and the comparison with the reference, which runs in a second copy. It runs every possible row or sequence of a table or entry when [all of them fit the budget](../guides/discovery.md#every-possible-case). Otherwise, for each seed it generates `budget.cases` rows, split evenly between the tables of `cases`, and `budget.cases` sequences, split evenly between the sequence entries; it shrinks each counterexample of a table, a sequence or a difference in at most `budget.shrink` runs, and, when the campaign has a `budget`, runs all of it within `budget.wall` from the end of the environment's `up`. [Discovering cases](../guides/discovery.md) covers how each key runs, what counts as a counterexample or a discard, reading the result, and replaying and promoting what it finds.
