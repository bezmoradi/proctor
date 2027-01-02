# Discovering cases

`proctor discover` looks for what your specifications don't check yet. It reads the [discovery campaign](../reference/discovery.md) and runs each part it gives against the application from a copy of the working tree:

- `cases` generates rows for a table from a domain for each column, and reports each row whose table's `expect` fails as a counterexample, shrunk to the simplest row that still fails the same assertion and nothing new ([Choosing domains](#choosing-domains)).
- `checkpoints` checks the environment invariants after each prefix of a scenario's steps, run with the scenario's cleanup, not only after the whole of it ([Checkpoints](#checkpoints)).
- `implications` checks a claim on every fact a scenario's or table's steps produce ([Implications](#implications)).
- `sequences` runs scenarios made of a template's steps in generated orders ([Sequences](#sequences)).
- `faults` runs scenarios with a [fake](../concepts.md#drivers-fakes-and-simulators)'s fault added first ([Faults](#faults)).
- `expectations` changes each expectation of a scenario's steps slightly, one at a time, and reports each under which the scenario still passes as an expectation that checks nothing ([Expectations](#expectations)).
- `differential` runs the generated rows against the application and a reference build, and reports where their facts differ ([Comparing with a reference](#comparing-with-a-reference)).
- `catalogue` runs the checks each requirement names, and reports a requirement they checked only in part, or not at all, in the run ([Catalogue checks](#catalogue-checks)).

It runs in local mode only and never changes a verdict: what it finds is a candidate row, scenario or expectation, or an expectation to strengthen, and a code owner decides whether it goes into the specifications.

In short:

1. Make `up` build and start the copy it runs in, as for [mutation testing](mutation-testing.md#how-mutate-runs-the-environments-scripts), and not `prepare`, which runs in your checkout.
2. Pick a table whose `expect` holds for every value you can describe as a domain ([Choosing domains](#choosing-domains)), or the scenarios, claims, faults or requirements the other parts need.
3. Write the campaign in `proctor/discovery.yaml`, name it as `discovery` in `proctor.yaml`, and run `proctor validate`.
4. Run `proctor discover`, and read the result ([Reading the result](#reading-the-result)).
5. Replay a counterexample, promote it, and have a code owner add it ([Replaying and promoting](#replaying-and-promoting)).

```yaml
# proctor/specs/users.yaml
tables:
  - id: USR-T01
    name: a user with a name of 1 to 100 characters is created and reads back
    steps:
      - id: create
        do: api.request
        identity: admin
        with: { method: POST, path: /users, body: { name: "${row.name}" } }
        expect: { equal: { $.status: 201, $.body.data.name: "${row.name}" } }
        save: { user: $.body.data.id }
      - id: read
        do: api.request
        identity: admin
        with: { method: GET, path: "/users/${user}" }
        expect: { equal: { $.status: 200, $.body.data.name: "${row.name}" } }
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

[`examples/sample`](../../examples/sample/README.md#discovery) has a campaign with `cases`, `checkpoints`, `implications`, `sequences` and `faults`, and shows how to run `differential` on it.

## Choosing domains

A generated row gets the table's `expect` unchanged, so a row means something only when that `expect` holds for every value its domains can give. Choose domains that stay inside what the table claims: a domain of names the application must accept for a table that expects 201, and a separate table that expects 422, with its own campaign entry, for names it must refuse. A domain wider than the table's claim gives counterexamples that are the campaign's mistake, not the application's.

Each column but the first, which holds the case id, gets one domain. The values each kind gives first, in the order below from a place in it that the seed picks, going round to the start, before random ones:

| Domain | Values tried first | Then |
|---|---|---|
| `int` | `min`, `max`, each of `boundaries` with the values one below and one above it inside the range, and the value nearest 0 in the range; then, up to a quarter of the table's cases for the seed and inside the range, the values one below and one above each of the column's cells in the table's `rows`, whose own value the row already checks, and each whole number in the `requirement` of each `catalogue` entry whose `checked_by` names the table or one of its cases, with the values one below and one above it, since a value someone wrote down is often where the behavior changes | values drawn evenly from `min` to `max` |
| `text` | the empty text when `min` is 0, texts of length `min`, `min`+1, `max` and `max`-1, each of one class, and a text of each listed class | texts of a random length, short more often than long, from a random mix of the listed classes |
| `enum` | each value in turn, one a row, so a seed gives them all, as a `required` `<column>.each` asks, once the table's share of `budget.cases` is at least the number of values | values drawn evenly |
| `file` | a copy of `from` with one edit, and one with `edits` edits | a copy with 1 to `edits` edits |
| `list` | a list of `min` items and one of `max`, and one of the same item repeated (at least 2 and at most 4 items, within `min` and `max`) | a list of a random length, short more often than long, whose items are each drawn from `of`, or, for half of them, drawn from a few values drawn first, so lists with repeated items are common |

An `int` domain's value is a number in the row, or text, such as `"1000"`, when every row of the table holds that column as text, so a table whose rows write `[F-001, "250"]` for a command's argument gets text it can take. A text class gives its characters: `ascii`, printable ASCII other than the space; `unicode`, characters of two, three and four bytes in UTF-8; `control`, C0 controls, DEL and C1 controls; `spaces`, a leading or trailing space, or only spaces. A row's text holds only characters of the classes the domain lists. A `file` domain's edits delete a key, set a value to a boundary or wrong-kind value (such as `""`, `-1`, `9223372036854775807`, `null`, `[]` or `{}`), or add an unknown key; the edited file is written into the copy, beside `from`, as `discover-<case>-<column>` with the same extension, and removed once the case has run, so no later case or part of the campaign meets it, and the cell holds its path relative to `proctor/`, as `from` is. A step names it as `"proctor/${row.<column>}"`.

A `list` column's value is a list, which a step can take whole, such as `body: { items: "${row.items}" }`, or, when every row of the table holds the column as text, the list's JSON text, such as `"[0,0,0,0]"`, for a command's argument; `<column>.duplicates` counts a list in which two items are equal. A generated text, a text item and a list's JSON text are written into the row with each `$` right before `{` doubled, the [literal form](../reference/specifications.md#references-and-tables), so a value holding `${` reaches the step as drawn, and the report shows the row as a specification would hold it, such as `'$${'`; a sequence's arguments reach the step the same way, and the report shows them as drawn. A list whose JSON text can't be written, such as one holding the `enum` value `.nan`, is discarded with the reason, and when it is among the first rows the campaign is refused with it (DSC-10). `required` names the classes a run must exercise. A class counts once a row that hits it ran to a pass or a failure; a row that was discarded exercises nothing. `<column>.each` of an `enum` counts once every value has run, so `validate` refuses one with more values than the table gets cases over all the seeds (DSC-03): `budget.cases` is for each seed, split between the campaign's tables. A table that gets exactly as many cases as values still misses one when a row is discarded, so give it more.

### What validate can't tell

`validate` refuses a campaign that it can tell from the files finds nothing: a `required` class no row can reach, a shrink budget too small to shrink, a domain whose values the step can't take, a column no step uses (TBL-01) and a pattern that matches empty text (EXE-12). It runs nothing against the application, so these mistakes show only in a run, and each has a part of the report that shows it:

| Mistake | Where it shows |
|---|---|
| An `expect` that any answer meets, such as `matches: { $.body: "." }`, or that reads another field than the one meant | `expectations`, which reports it as `checks_nothing` ([Expectations](#expectations)), or a mutant no scenario kills ([Mutation testing](mutation-testing.md)) |
| A generated column the application never reads, or a route that doesn't exist, so every row gets the same answer | the values under `saw` that never varied ([What the rows saw](#what-the-rows-saw)) |
| A bug outside what the domains can draw | none: a campaign finds only what its domains reach, so compare them with the requirement ([Choosing domains](#choosing-domains)) |

To see that a campaign can find a bug at all, plant one: make the application break the rule, run the campaign, and check that it reports a counterexample. Do it once for each rule a table is there to test, before trusting a campaign that found nothing.

## How a run goes

1. Proctor validates the working tree as `validate` does, and stops with its findings (exit 3 or 4) when anything is wrong, the campaign included. Both add the rows each table's domains give first, for the first seed, and rows that hold every `control` character a domain can draw, to the table and run the checks a run makes on them, the drivers' included, and refuse a domain whose values the step can't take (DSC-10), such as a `control` character in a command's argument, instead of discarding every generated case like it.
2. It copies the files `git ls-files -co --exclude-standard` lists into a fresh folder under `$TMPDIR`, without `.git` and without ignored files, so a scenario whose steps run `git` or read an ignored file fails there, and the parts that run it report it as not passing unchanged; it runs the environment's `prepare` in your checkout, not in the copy, then `up` in the copy, with one [instance](environments.md#logs-numbers-and-what-is-left-running) number, as [mutate does](mutation-testing.md#how-mutate-runs-the-environments-scripts), but once for the whole run. `up` and `down` get the same variables, without `PROCTOR_MUTANT` and `PROCTOR_MUTANT_DIR`; their logs are `discover.up.log` and `discover.down.log` in the instance's folder. So `up` can't find what `prepare` built or cached under a name made from the working folder's path: build the application in `up`, a Go one with `-trimpath`, without which Go's build cache misses in each copy's new folder, and have `prepare` leave what `up` takes in `PROCTOR_RUN_DIR`. With `differential`, it also starts the reference in a second copy ([Comparing with a reference](#comparing-with-a-reference)). Each run needs the state the one before cleaned up, and a cleanup step that acts destructively on a fixed target is skipped, as `cleanup_unguarded`, when the step that guards it failed ([Cleanup](specifications.md#cleanup)), which is just when a row fails: name what a scenario creates, and its cleanup deletes, by `${run.id}`, and what a table's row creates by a [`${uuid.<label>}`](../reference/specifications.md#uuids), since a table's rows share one `${run.id}`, so the first counterexample doesn't end the campaign with the state it left ([State left behind](#state-left-behind)).
3. It starts the drivers once with the unchanged specifications, as a run does. When they refuse the configuration, such as a command whose argument file a pull request could change (CLI-04), or the binding `up` wrote doesn't read, such as one with an unknown key, nothing runs and the result is `invalid` (exit 3), as `proctor run` gives, with the drivers' message. When a target isn't ready within `--ready-timeout`, or an interrupt comes, nothing runs either, and the result is `error` (exit 2), with the summary line `no part ran:` and the report's `readiness`, or that the run was interrupted. Each later run starts the drivers again, and when one of them is refused for an integrity violation, as `proctor run` would refuse it (exit 4), such as a driver program whose checksum no longer matches (INT-17) or a driver proof that failed, the whole run stops there: nothing more runs, of any part, shrinking stops (`stopped`), and the result is `integrity_violation` (exit 4), with the summary line `no result counts:` and the violation, whatever was found before it. A refusal by the drivers' checks of what a run sends, such as a step's argument (CLI-03), isn't a violation: that run is discarded, as below.
4. It runs the campaign's parts in this order, all in the same copy and instance: the catalogue's checks, the checkpoints, each scenario and table an implication names that neither ran, the sequences, the generated rows of `cases`, the scenarios with a fault, the scenarios with each expectation changed, and the comparison with the reference.
5. For `cases`, it runs [every possible row](#every-possible-case) of a table when all of them fit the budget. Otherwise, for each seed, it generates `budget.cases` rows, split evenly between the campaign's tables, the first tables taking one more when it doesn't divide. Each row's case id is `gen-<seed>-<n>`, numbered across the tables of the seed. A row equal to one of the table's rows, or to an earlier generated one, is counted as a duplicate and not run. A row with a cell that can't be written, such as a list holding an enum's `.nan`, is discarded with the reason, and is a duplicate only of an earlier one drawn with the same values.
6. It adds the rows to the table, in memory, 25 at a time, and runs the same checks `validate` runs on the changed specification, the drivers' own checks included. A row the checks refuse is discarded, with the finding as its reason; the others run through the table, its setup, cleanup and teardown included, as `proctor run --only` would run them.
7. A row whose table's `expect` FAILs is a counterexample, and so is one that leaves state behind: an environment invariant FAILs after it ([State left behind](#state-left-behind)), and one that makes the application log an error ([The application's log](#the-applications-log)). A row that gives neither a pass nor a failure that counts is `unjudged`: it gave ERROR, such as a call the application never answered (`context deadline exceeded`) or dropped, wasn't run, such as when its file couldn't be written into the copy, failed for a reason no step, invariant or log line of its own shows, had a cleanup that didn't pass, or an environment invariant errored after it. It is never a counterexample, since Proctor can't tell a fault of the application from a broken environment, and never a pass: one is enough to make the run inconclusive, whatever `max_discard` says ([Reading the result](#reading-the-result)). Rows of one table whose first failing assertion is the same one (the same step, kind and path, and the same claim of a list of claims) are one counterexample, shown by the simplest of them and listing every other row that failed the assertion under it; what else a row fails isn't lost ([Every failure](#every-failure)). A secret found in a fake's log or in telemetry is the same assertion wherever its entry stands there, so one leak is one counterexample. The simplest row is decided column by column, in the table's order, at the first column where two rows differ: the integer nearer the value shrinking moves towards, the shorter text and then the one with fewer bytes, the earlier `enum` value, or the file with fewer edits; on a tie the row that ran first stays.
8. It shrinks each counterexample, then runs `down`.

With `--reuse-instance N`, steps 2 and 8 run no scripts but the `up` and `down` of the reference, if there is one: the campaign runs against an instance `proctor env up` keeps up ([Keep an environment up](environments.md#keep-an-environment-up)).

Under each table's counts, the terminal shows how long its cases took, such as `took 18s, 400ms a case`, shrinking left out; the report has it as `duration_ms`. With a `budget.wall`, Proctor warns on stderr during the run, once, when cases take so long that the ones left won't fit in what's left of it, so you can stop and lower `budget.cases` or raise `budget.wall` instead of waiting for an inconclusive result (feature `discover.case_time`).

Rows and sequences come from a PCG generator seeded with the seed and the table's or sequence entry's id, with whole-number arithmetic only, so a seed gives the same rows and sequences on every machine while the campaign, the tables and templates it names (their columns, rows and steps), the files its `file` domains start `from` and the Proctor release stay the same. The report's `generator` names the SHA-256 of the whole campaign file.

### Every possible case

A table or sequence entry may use its share of `budget.cases` once for each seed. When it has no more possible cases than that, discover draws nothing: it runs each possible case exactly once, whatever the seeds, the simplest first (feature `discover.every_case`).

- A table's possible rows are every combination of its columns' values. Values of `int` and `enum` domains, and lists of them, can be listed; those of `text` and `file` can't, so a table with either is always a sample. A row equal to one of the table's own rows runs too, so that nothing is left out.
- An entry's possible sequences are every order of its operations from `min` to `max` steps in which each operation finds the values and handles it uses and the cleanup finds its own, with every combination of their `arguments`. An entry whose operations have more than 100,000 orders to look through is a sample.
- Each case's id is `gen-all-<n>` or `seq-all-<n>`, and it has no seed.

Under the counts, the terminal says which search it was: `all tried: every possible case ran to a pass or a failure`; `NOT all tried`, with how many didn't, when one was discarded, unjudged or not run, such as when `budget.wall` ran out; or `a sample:` and why, such as `a sample: more cases are possible than the 20 budget.cases gives over the campaign's seeds`. The report has it as `possible`, `all_tried` and `sampled`. To turn a sample into a complete search, narrow the domains or raise `budget.cases`. All tried means that every case within the bounds the campaign declares ran once; it says nothing about values outside them, or about what the table's `expect` doesn't claim.

`seeds` and `budget` are needed only when the campaign has `cases`, `sequences` or `differential`, and `validate` refuses them without those (DSC-02). With a `budget`, `budget.wall` limits the time from the end of `up` to the end of the last run, every part of the campaign included; when it runs out, the run in progress stops, what wasn't run is counted as `not_run`, and the result is inconclusive. Without one, nothing limits the run but the drivers' and the scripts' timeouts, and the report has no `budget`. [An interrupt](../reference/cli.md#how-an-interrupt-ends-a-command) stops it the same way, and it still runs `down`.

A checkpoint's prefixes, a sequence and a scenario with a fault's step added first are scenarios discover makes itself, from memory: `validate` doesn't check them, and of the drivers' checks the run makes, only EXE-07 isn't judged. A prefix or a sequence may end on an act with no later step to read it, and the step a fault adds changes the fake, not state a later step reads; the invariants checked after each prefix, and for a fault the fake's own record of what the fault changed ([Faults](#faults)), check what they leave instead.

## Shrinking

Shrinking tries simpler rows, first each column in turn at the simplest value of its domain, except a `file`, so one long irrelevant value doesn't outlast the budget, then one column at a time, and keeps one only when the counterexample's assertion is among those it fails and it fails nothing that the original row didn't: a row that fails anything new may fail for another reason, so keeping it could turn one bug into another. A try may fail fewer assertions than the original, and what it fails, kept or not, isn't lost ([Every failure](#every-failure)). After a kept try, the next try is the same one again on the simpler value, such as halfway again for an `int`, before the column's later tries. After each `int` column's own tries come its trades with each later `int` column: the column's tries again, each with the later column at the end of its range on the side of its value, `max` when the value is at least the value nearest 0 and `min` otherwise. Rows are compared column by column ([How a run goes](#how-a-run-goes)), so a row whose earlier column is simpler is simpler even when a later one grows: with a failure that needs `qty × unit` at least 2³¹, `[21612, 99366]` becomes `[21475, 100000]`, which the later column's own tries then can't make simpler. Each try is a run with a fresh row through the table's cleanup, so the instance stays up. A try the checks refuse doesn't count against `budget.shrink`, the most runs a counterexample may take; a try already made isn't made again.

| Domain | Tries, in order |
|---|---|
| `int` | the value nearest 0 in the range, then halfway from the value towards it, a quarter of the way, and so on down to a step of 1 |
| `text` | the first `min` characters, each made simple; every character made simple; the first half; each character replaced by each of its simpler characters in turn; when the domain lists `unicode`, each pair of neighbouring characters joined into the one character of their joint UTF-8 length, at most 4 bytes (`é` for 2, `€` for 3, `😀` for 4), never below `min`; each character removed in turn, never below `min`. A character's simpler characters are, for a `unicode` character when the domain lists `unicode`, first the one of its own UTF-8 length among `é`, `€` and `😀`, then `a` when the domain lists `ascii`, then `é`. The first and the join keep every later byte where it was, so a text that fails because of where a byte falls, such as a program that cuts it to its first 12 bytes inside a character, shrinks to the fewest characters that still put it there; a character that must stay non-ASCII to fail still becomes `é`. Made simple, a character becomes `a` when the domain lists `ascii` and `é` otherwise; a space and a control character stay as they are and aren't joined |
| `enum` | each value before it in `values`, in order from the first |
| `file` | the file without each one of its edits in turn, never fewer than one |
| `list` | the first `min` items; every item made simple; for `int` items, when at least two aren't the value nearest 0, all of them moved towards it together, first each by the smallest of their distances less 1, then each by half its distance, so `[18, -18]` can become `[1, -1]`; the first half; each item removed in turn, never below `min`; each item's own tries, in turn, as its domain shrinks |

Before shrinking, Proctor runs the counterexample once more, and after shrinking it runs the shrunk row again up to five times, stopping at the first run that doesn't fail the counterexample's assertion, all counted against `budget.shrink`, which is therefore 0 for no shrinking, or at least 7, since a row that fails only sometimes would spend the budget on tries that pass by chance and end on a row that doesn't fail again. Every one of these runs repeats an input that already failed once, so a row that fails half the time still passes all six with a chance of 1 in 64, and one that fails four times in five with a chance of about 1 in 4; a row that always fails takes all six. When any of these runs passes or fails another way, shrinking ends `flaky`; when one gives no result, such as a log line Proctor can't read or a call its driver couldn't answer, it ends `unconfirmed`, which says nothing about whether the row always fails. Either way with what the run did: before shrinking the row isn't shrunk, and after it the original row, which failed twice, is kept as the shrunk one. One that also fails something new still counts as failing the same way; the new failure isn't listed under the counterexample but becomes one of its own. Proctor doesn't run again a counterexample that left state behind, a difference from the reference, or any counterexample when `budget.shrink` is 0.

Shrinking ends `minimal` when a whole round of tries keeps none, so no single try above makes the row simpler; `budget_spent` when `budget.shrink` ran out first; `flaky` or `unconfirmed`, as above; or `stopped`, with the reason, when `budget.wall` ran out, the run was interrupted, an environment invariant errored after a try, a try couldn't be built from its values, or a run left state behind ([State left behind](#state-left-behind)). A difference from the reference shrinks the same way ([Comparing with a reference](#comparing-with-a-reference)), and a sequence by its steps ([Sequences](#sequences)).

A counterexample's message is the one its shrunk row gave. When the original row's differs, such as another value got, the terminal prints it under that row as `which failed with:`, and the report holds it as `original_message`.

## Every failure

A row can fail several assertions of its steps at once. The first, in the order the report lists them, identifies the counterexample; the others that its shrunk row fails are listed under it, as `also fails:` on the terminal and `other_failures` in the report. So one bug that breaks five assertions of a row is one counterexample that lists four more.

Once every counterexample is shrunk, an assertion that a generated row or a shrinking try failed, and that no counterexample of the table is about or lists, is a bug that would otherwise go unseen: it becomes a counterexample of its own, from the simplest row that failed it, and is shrunk in turn within its own `budget.shrink`, and so on until none is left. It gets a case id of its own (the next `gen-<seed>-<n>` of the seed, or the next `gen-all-<n>`) when its row came from a shrinking try, whose counterexample `found_while_shrinking` then names, or when another counterexample already has the row's id. When it failed at the step its `found_while_shrinking` counterexample failed at, the terminal says that both may be one bug, since one bug can fail another claim of its step for another value: discover counts assertions, not causes. A listed assertion can also hide a second bug behind the same assertion. So the other rows that failed it, `also_failed`, each come with their message, and the terminal lists those with other values apart, such as `and with other values in gen-1-7: value differs: expected 201, got 409`. Run the campaign again after a fix: a row that still fails it comes back.

When a table has a counterexample, discover also runs the table's own rows once, after shrinking, and names each that fails, as `the table's own row O-002 fails too` and in the family's `written_failed`: the values it generated then aren't what the failure needs. An own row that gives neither a pass nor a failure, such as when the environment stopped answering, is an `INCONCLUSIVE` line with the reason, and is in the report's `inconclusive`; the result stays `counterexample`.

Two kinds of failure are listed and never become a counterexample of their own, nor decide whether a try is kept, since they can come from the failure before them: one of a step that ran after a failure skipped an act, marked `(after a skipped act)` as in [a run](failures.md), and an environment invariant that failed when a cleanup step was skipped because the row failed.

The other parts do the same:

- a sequence lists the other assertions its shrunk steps fail, and one no sequence counterexample of the entry covers becomes one of its own, with the case id `seq-<seed>-<n>` or `seq-all-<n>`;
- a difference lists the other steps and paths where its shrunk row differs, as `other_differences`, and one no difference covers becomes one of its own;
- an implication's counterexample lists the other assertions of `then` that the same fact fails, and one none covers becomes one of its own;
- a catalogue check, a fault's run and control, and an unchanged scenario of `expectations` list them, a table's check also each other case that failed and what it failed that no earlier case did;
- a checkpoint's catches hold each failing assertion of each invariant, and a reason that names a failed scenario names each assertion it failed.

A replay reproduces when the counterexample's assertion is among those the run fails.

## The application's log

With [`app_logs`](specifications.md#application-logs) in `proctor.yaml`, an application that answers as expected but logs an error has failed, in a campaign as in a run. The log is judged for each scenario alone, but once for all the rows of a table that run together, so when the log of a batch fails, discover runs its rows again in halves, down to single rows:

- The rows of a half that passes have passed.
- A row whose log fails when it runs alone is a counterexample at `app-logs` instead of a step, with the log line as its message, hidden and redacted as in a run. It is confirmed, shrunk, replayed and promoted as any other.
- When no smaller run fails the way the larger one did, such as when only rows that run together log the error, or a background task logged it, the rows that passed on their own are `unjudged`, with the line in the reason, and the run is inconclusive. So are the rows not yet run again when `budget.wall` runs out. A background error that comes while one row runs alone is a counterexample of that row, whose shrink ends `flaky` unless the error comes again.
- A row that fails a step in such a batch keeps that failure and lists its log's beside it ([Every failure](#every-failure)).

Two log lines are the same failure when their level and the words of their message are the same, leaving out what changes from run to run: every part of the message that holds a digit, such as an id or a time, single letters, and the words of the row's or sequence's own values. `seat 23 sold twice` and `seat 7 sold twice` are both `unexpected_log ERROR seat sold twice`. A word without a digit can change from run to run too, such as a random id of letters. When the same row or sequence, run again, logs a message of the same level that shares at least half of its words, discover takes the words that differ as ones that change, and from then on compares messages without them, when the words left are at least half of the message. Before it reports different rows' or sequences' messages of that kind as failures of their own, it runs each once more to find out, unless `budget.shrink` is 0. A replay, or the rerun of a promoted file, that logs another message at the same level, sharing fewer words, is `discarded`, never `does_not_reproduce`, since it can't tell whether it is the same failure. A line that holds a credential or secret is a `secret_in_log` failure. One outside every scenario's window, such as at start-up, which makes `proctor run` fail, makes the campaign inconclusive, with the message a run gives; each such line counts once in the campaign.

A table's `expect_logs` covers its rows together, so an entry the generated rows of a batch didn't log can't be blamed on one of them: they are `unjudged`. One the batch did log isn't asked again of its halves. A line that doesn't read under `app_logs`, or whose level isn't mapped, makes a run ERROR, so discover runs its batch again in halves too: only the row that wrote it is `unjudged`, with the line in the reason, or every row that passed when no smaller run writes one.

In the other parts:

- a sequence that fails only on its log is a catch of kind `app_log`, after its last step, and one that lacks a line its template's `expect_logs` names is `unjudged`;
- a scenario with a fault that logs an error failed, so it is as expected with `expect: fail` and a counterexample with `expect: pass`, as `proctor run` would fail it;
- a catalogue check fails on its log as on a step; when the catalogue names cases of one table and their shared log fails, discover runs them again in halves, as it does generated rows;
- a scenario or table an implication is on that failed only on its log makes the run inconclusive, though its facts count;
- a template, a fault's control, a checkpoint's full run or an unchanged scenario of `expectations` that fails on its log didn't pass, and a checkpoint's prefix or a changed expectation whose run fails only there is inconclusive;
- a comparison with the reference compares facts only, so a case whose log failed on either side is compared.

## What the rows saw

A campaign can find nothing because its rows never reached what it is about, such as orders that were all refused. So for each table, under its counts, the terminal shows the values the table's `expect` saw in the generated rows that ran to a pass or a failure, by step and path, and the report holds them as `observed`:

```text
    required size.max: exercised, by 1 of the 44 rows that ran (passed 1, failed 0)
      there step order: $.body.outcome: "refused" in 1 row
    saw step order: $.body.outcome: "refused" in 35 rows, "created" in 9 rows
    saw step order: $.body.total: 31 distinct values in 44 rows
```

- A path shows only when `expect` names it, in `equal`, `differs`, `matches`, `contains`, `excludes`, `at_least`, `at_most`, `present` or `absent`, or as a list in `any`, `none`, `count`, `length` or `unordered`, which show how many elements it had, since a `none` on a list that was always empty has judged nothing: to see an outcome, claim something of it that holds for every row, such as `matches: { $.body.outcome: "^(created|refused)$" }`.
- Paths whose values varied come first.
- Only single values count: what a list or a mapping holds isn't shown, and neither is a value the driver cut or left incomplete, one read after a skipped act, or the value under a `present`.
- The values come most frequent first; with more than 5 distinct ones, only their number. Rows with nothing at the path are counted apart, as `nothing there in 3 rows`, such as an error's body without the field a success has. A value over 200 bytes is cut in the report, and one over 48 bytes on the terminal, which shows at most 10 paths of a table: at its end, with its length, or, when a path's values start alike, to where they differ, with the byte it starts from.
- A class in `required` shows how many of the rows that ran hold it and how many of those passed, and what they saw at the paths whose values varied, so a class only one refused row holds is seen as that.
- The report also holds every row that ran, as `ran_cases`, with its `result`.
- Secrets are hidden as in an assertion's message, as `[redacted]`, so values that differ only in a secret count as one. A value a later case saves as a secret is hidden in what earlier cases showed too, here and in every message and reason of the report; only the rows and steps `discover` generated are left as they are, since `--replay` runs them. Two such values that differ only in that secret still count as two.

When two or more rows ran and nothing `expect` saw ever varied, the terminal says so with a `WARNING` and the report has `unvaried: true`; the result stays what it was (feature `discover.unvaried`). A list or mapping that `equal`, `differs` or `unordered` compares whole, the names a `keys` compares, and the values an `any` or a `count` found in an element, count here too, though they aren't shown.

Read them before trusting a campaign that found nothing: when almost every row took one path, narrow the domains, or give the other path a table and entry of its own.

## State left behind

After each scenario a run makes, Proctor checks the environment invariants, as `proctor run` does ([Environment invariants](specifications.md#environment-invariants)). The first run after which one FAILs left state behind, and every later run would start in it, so nothing after it can be told apart from it. From then on no part of the campaign runs anything: every later run, of any part, is `not_run` with that reason, shrinking stops, and the result is at least inconclusive (exit 2), with the reason in `inconclusive`. A run that starts with an invariant failing already is treated the same way.

A cleanup step that didn't run as `cleanup_unguarded` is often why: the reason names it, such as `the environment invariant empty failed after gen-1-4, whose cleanup step wipe didn't run (cleanup_unguarded), so …`, and so does each counterexample whose run skipped one, whether or not an invariant noticed, as `skipped_cleanup` in the report. Target `${run.id}`, in a table a `${uuid.<label>}`, or a saved value in that step, so it runs whatever failed.

What the run that left the state is depends on who made the scenario:

- A scenario discover made itself is a catch of kind invariant: a generated row is a counterexample whose `invariant` names the invariant, unless an assertion of its steps failed too, which then comes first; a fault's run is a counterexample whatever its `expect`, unless the scenario failed, as it must, and that skipped its cleanup; and a checkpoint's prefix is a catch and a sequence an invariant catch, each with the invariant's failing assertion.
- A scenario of the suite, run as it is, leaves state behind that `proctor run` reports already: a catalogue check is discarded, a checkpoint whose whole scenario did it is `inconclusive`, a sequence whose template did it is `not_run`, and a fault's control fails, so the fault isn't judged.
- A comparison with the reference that left state behind, on either side, is `unjudged`.

## Checkpoints

`checkpoints` names scenarios whose [environment invariants](specifications.md#environment-invariants) Proctor checks after each prefix of its steps, not only after the whole scenario, to find state that is wrong partway through: a step that leaves the data inconsistent until a later step of the same scenario mends it, which no run of the whole scenario shows. It needs `invariants` in `proctor.yaml`; without them each checkpoint is `not_run` and the run inconclusive.

For each scenario, Proctor first runs it whole. Then it runs its prefixes, shortest first: the first step, then the first two, and so on, each with the scenario's setup and cleanup, and checks the invariants after each, as `proctor run` does after a scenario. So the invariants after prefix k see what steps 1 to k leave once the cleanup has run. A scenario of n steps takes n runs.

| Status | When |
|---|---|
| `held` | the whole scenario and every prefix passed, and the invariants held after each |
| `caught` | an invariant FAILed after prefix k, though the whole scenario left them holding: a counterexample (exit 1). It names the step k, its id, the invariant and its failing assertion. Since prefixes run shortest first, it is the shortest prefix that fails, among those not discarded |
| `inconclusive` | the whole scenario failed, errored or left state behind, which `proctor run` reports already; or a prefix was discarded: one of its steps failed though it passed in the whole run, its cleanup didn't pass (such as one that uses a value only a later step saves), an invariant errored, or the drivers' checks refused it; or the run stopped |
| `not_run` | `proctor.yaml` declares no invariants, or the run stopped before it |

A catch leaves state behind that the invariants find wrong, so the scenario's longer prefixes aren't run, and neither is anything after it ([State left behind](#state-left-behind)).

## Implications

An implication says that whenever a step's fact matches `if`, `then` holds on the same fact: `on` names the scenario or table whose steps it covers, `if` gives paths into the fact and the values that make it apply, and `then` is written as a step's `expect`. Proctor checks it on the facts of the first run of each scenario and case of `on` while discover runs: the scenario's run by the catalogue or a checkpoint, a table's own rows and, when `cases` names the table, its generated rows. A later run of the same scenario or case adds no facts, so a checkpoint's prefixes, shrinking's tries, a scenario run with a fault and a comparison with the reference aren't counted again, and neither is a run in an environment left dirty ([State left behind](#state-left-behind)). To have facts to check, discover runs each scenario and table an implication names once, unless the catalogue or a checkpoint ran it already. It never runs a step again for an implication: it judges the facts the run produced.

`if` applies when each of its paths `equal`s its value. Only verification steps count: a scenario's `steps` and a table's `do` or `steps`, not setup, cleanup or the invariants; a step with `repeat` gives one fact for each repetition, and a step whose result is ERROR gives none, so a scenario or case of `on` that gives neither a pass nor a failure makes the run inconclusive (exit 2): its missing facts were never checked. The implication's `problems` count them and name the first with its cause; an unjudged generated row is reported under its table instead. The fact is the one the step's own `expect` judged, the last sample of an `eventually` step. The report shows values as a run's report does, with secrets and redacted values hidden.

A `then` that FAILs is a counterexample (exit 1): the implication, `on`, the scenario or case id, the table, the generated row when it was one, the step and the failing assertion. The failures of the same assertion of one implication are one counterexample, with the other scenarios and cases under it. Each implication reports how many facts of `on` it saw, how many matched `if`, and how many of those held or failed; one whose `if` matched no fact is `unexercised`, and the run is inconclusive (exit 2), since a claim that never applied checked nothing.

So an implication also says that an outcome must come up. Put the outcome under `if`, and what must be true of it under `then`:

```yaml
implications:
  - id: REFUSED-SEEN
    on: WITHDRAW-T01
    if: { $.stdout_json.outcome: refused }
    then: { equal: { $.stdout_json.balance: 100 } }
```

When the campaign's amounts never go over the balance, no withdrawal is refused, and the run is inconclusive:

```text
INCONCLUSIVE  implication REFUSED-SEEN: unexercised: its if matched none of the 20 facts of WITHDRAW-T01 that ran
```

Widen the domain, or add a row that reaches the outcome. For generated sequences, use [`must_see`](#outcomes-that-must-come-up).

## Sequences

A sequence entry builds scenarios from the steps of a template scenario, `from`, in orders the generator picks, and runs each one prefix by prefix, with the invariants checked after each prefix. `operations` lists the template's steps a sequence is made of, by id, and `length` the fewest and most steps; each sequence keeps the template's setup and cleanup.

Before it generates any, Proctor checks the template: it must be a scenario of its own, not a table's case; it must have a `cleanup`, which `validate` requires too (DSC-05); and it must pass on its own with the invariants holding, which is the evidence that its cleanup returns the state its steps change. A template without a cleanup can't reset: each sequence would start where the one before stopped, so neither a catch nor a replay could be trusted. A template that fails any of these makes its entry `not_run`, and the run inconclusive.

It runs [every possible sequence](#every-possible-case) of an entry when all of them fit the budget. Otherwise, for each seed, it generates `budget.cases` sequences, split evenly between the entries, the first ones taking one more when it doesn't divide, apart from the rows `cases` generates. So a new entry or table lowers the share of the others unless `budget.cases` grows with it, which `proctor diff` lists as `discovery_budget_lowered`. Three sequences in four take `max` steps and the rest a length drawn from `min` to `max`, since every step's assertions are checked, so a longer sequence also checks what each of its shorter starts would. About half of the sequences [leave some operations out](#operations-left-out). Each step is then drawn evenly from the operations that can come next: an operation that uses a saved value (`${name}`) or a handle (`on`) only after a step that saves or opens it, the template's setup included, and an operation that saves a value or opens a handle at most once, as `validate` requires of a scenario. When no operation can follow, the sequence ends; one shorter than `min`, or whose cleanup uses a value none of its steps saves, is discarded. Each one's case id is `seq-<seed>-<n>`, numbered across the entries of the seed; an operation that appears again gets the id `<step>.<n>`, such as `rename.2`. A sequence equal to an earlier one is drawn again once, with a length drawn from `min` to `max`, so a small space of longest sequences doesn't spend the budget on repeats; when that one is equal to an earlier one too, it is a duplicate and isn't run.

Each sequence runs prefix by prefix, as a checkpoint does: its first step, its first two, up to the whole, each with the setup and cleanup and the invariants after it, so a sequence of n steps takes up to n runs. Without invariants only the whole sequence runs, and sequences run 25 to a run, as rows do, each as a scenario of its own, with its own `${run.id}` and the template's setup and cleanup, so the drivers start once for 25 sequences instead of once for each. A run the drivers' checks refuse is split in halves until each refused sequence runs alone. A catch is a FAIL of a declared assertion of one of its steps (kind `step`), an invariant that FAILs after prefix k (kind `invariant`), or a failure of the application's log (kind `app_log`, [The application's log](#the-applications-log)), and it ends the sequence; a sequence that gives ERROR, has a cleanup that didn't pass or after which an invariant errored is `unjudged`, as a row is, and makes the run inconclusive; one the drivers' checks refuse is discarded; and a run that started with the invariants failing isn't run ([State left behind](#state-left-behind)). Catches of one entry that fail the same way, the same kind, operation (or invariant), assertion kind and path, are one counterexample, shown by the sequence with the fewest steps up to its catch (on a tie, the one that ran first), with the other sequences under it. As after a checkpoint's catch, nothing runs after an invariant catch.

Choose operations whose `expect` holds wherever the generator can place them, as a domain must stay inside its table's claim: a read that expects the user to be there doesn't belong with a delete, which can come before it. Keep such a step in the template, outside `operations`; [`examples/sample`](../../examples/sample/README.md#discovery) does that with its delete.

Shrinking first drops the steps after the failing one, then deletes one step at a time, then halves, quarters and so on of what is left, keeping a candidate only when the counterexample's failure is among its own and none is new, as for a row ([Shrinking](#shrinking)); each try is one run of the whole candidate, counted against `budget.shrink`, and a candidate that breaks the rule above for saved values and handles isn't run. Like a row, it is run once more before shrinking and its shrunk steps up to five times more after ([Shrinking](#shrinking)), and it ends as a row's does: `minimal`, `budget_spent`, `flaky` or `stopped`. An invariant catch isn't shrunk beyond its shortest prefix, since it left state behind that every try would meet: its shrink is `stopped`.

### Operations left out

When every sequence mixes all operations, a bug that needs one of them missing, or another many times in a row, is hardly ever met: a buffer that breaks at its seventh item stays below that while `pop` and `clear` keep coming. So for about half of an entry's generated sequences, discover first leaves each operation out with a chance of one half, and builds the sequence from the others (feature `discover.leave_out`).

An operation stays when the others need it: when it gives a value or handle that a remaining operation or the cleanup uses, or when the `model` would be left without a write or move, or without a read. A sequence that can't be built from what remains, such as one that would be shorter than `min`, is built from all operations. The seed decides all of this, so it gives the same sequences every time.

This helps with bugs that need few operations and costs a little with bugs that need them all. An entry whose [possible sequences](#every-possible-case) all run doesn't need it and isn't changed by it.

### Outcomes that must come up

A campaign whose sequences never reach what it is about finds nothing and looks like a pass. `must_see` names the outcomes that have to come up at least once in an entry's sequences (feature `discover.sequence_must_see`):

```yaml
sequences:
  - id: ACCOUNT-SEQ
    from: ACCOUNT-001
    operations: [deposit, withdraw, total]
    length: { min: 2, max: 8 }
    must_see:
      - { on: withdraw, if: { $.stdout_json.outcome: refused } }
```

- `on` names one of the entry's `operations`, and `if` gives paths into its fact and the values they must equal, as an [implication's](#implications) `if` does.
- An outcome that no sequence reached is `unexercised`, and the run is inconclusive (exit 2). Give the sequences what reaches it: more steps, more `budget.cases`, or `domains` with other values.
- Proctor looks at each generated sequence that ran to a pass or a catch, and counts a step once, however many prefixes ran it. The template's own run, shrinking and an unjudged or discarded sequence don't count.
- The operation's own `expect` has to allow the outcome, such as `matches: { $.stdout_json.outcome: "^(done|refused)$" }`. When it doesn't, the step that reaches the outcome is a counterexample.

A useful outcome is one that only the right steps lead to: a refusal, an empty list, a second page, a retry. One that always happens, such as status 200, is met by any sequence and says nothing.

For a table or a scenario, an [implication](#implications) says the same: one whose `if` matched nothing is `unexercised` too.

### Arguments and a model

A sequence of the template's steps as written repeats the template's values, so a bug that needs other keys, other values or a read after the right writes stays out of reach. `arguments` gives an operation values generated for it, and `model` says what the reads among the operations must return after the writes and deletes before them:

```yaml
# proctor/specs/kv.yaml: KV-001's steps put, get, del and gone, with kv-reset as its cleanup
# proctor/discovery.yaml
sequences:
  - id: KV-SEQ
    from: KV-001
    operations: [put, del, get]
    length: { min: 1, max: 8 }
    arguments:
      put: { key: "$.args[0]", value: "$.args[1]" }
      del: { key: "$.args[0]" }
      get: { key: "$.args[0]" }
    domains:
      key: { enum: { values: [a, b] } }
      value: { int: { min: 0, max: 3 } }
    model:
      writes: [put]
      deletes: [del]
      reads: { get: { fact: $.stdout_json.value, absent: null } }
```

- Each step of an operation with `arguments` draws a value for each argument from its domain: one time in four a value an earlier step of the sequence drew for the same argument, so steps meet on the same key more often than chance gives; otherwise one time in four from the values the domain gives first, and else at random; and the value replaces the one the step's `with` holds at the argument's path. Where the step holds text there, an `int` is written as text, such as `"3"`, as a command's argument needs.
- With a `model`, Proctor keeps a map from key to value as it composes the sequence: a write sets its `key` argument's value to its `value` argument's, and a delete removes it. A read's expectation then says what the map holds: its step's claims on `fact` are removed, and `equal` on `fact` added, with the value the last write gave the key, as its domain gives it (a number for `int`), or `absent` when none did. The step's other claims, such as on `$.exit_code`, stay. So a read that returns what a write before it didn't leave is a catch of kind `step`, failing that `equal`.
- A step shows in the report as its operation followed by its arguments, such as `put {key: a, value: 2}`, and as its operation alone when it has none. The catch names the operation, so a sequence whose arguments shrinking changed still fails the same way.
- Shrinking deletes steps as above, then makes each value that two or more arguments share, in one step or several, simpler in all of them at once, each by its own domain's tries, such as `b` to `a` for every `key: b`, or `from: B, to: B` to `from: A, to: A`; then each argument simpler, one at a time, as a row's column shrinks; then, as a row's `int` columns trade ([Shrinking](#shrinking)), deletes a step while an `int` argument of a later step goes to its far end, and makes an `int` argument simpler while a later one goes to its far end. So a counterexample ends as the fewest steps with the simplest values that still fail, the earlier steps' values simplest first, such as `del {key: a}, put {key: a, value: 0}, get {key: a}`.
- `--replay` reads each step back, and discards a sequence whose steps name an argument the entry doesn't give, or a value outside its domain. A promoted sequence's steps hold the generated values in their `with`, and each read the `equal` the model wrote, or a move that must be refused the `refused` answer, so the file runs as a scenario of its own.

Choose a read's `fact` as the value itself, such as a JSON field, since the model compares it with the value written, whole: a command that prints `1` and a newline gives `$.stdout_text` `"1\n"`, which isn't `1`.

### States and forbidden moves

A sequence only shows that what is allowed works, unless something says what must be refused. For a thing that goes through states, such as an order, a `model` can list the states, what each operation does in each one, and the answer to a move that must be refused (feature `discover.sequence_states`):

```yaml
sequences:
  - id: ORDER-SEQ
    from: ORDER-001
    operations: [pay, ship, cancel, status]
    length: { min: 2, max: 10 }
    arguments:
      pay: { key: "$.args[0]" }
      ship: { key: "$.args[0]" }
      cancel: { key: "$.args[0]" }
      status: { key: "$.args[0]" }
    domains: { key: { int: { min: 1, max: 2 } } }
    model:
      states: [open, paid, shipped, cancelled]
      start: open
      moves:
        pay: { open: paid, paid: refused, shipped: refused, cancelled: refused }
        ship: { open: refused, paid: shipped, shipped: refused, cancelled: refused }
        cancel: { open: cancelled, paid: cancelled, shipped: refused, cancelled: refused }
      refused: { equal: { $.exit_code: 1, $.stdout_json.error: wrong_state } }
      reads: { status: { fact: $.stdout_json.state } }
```

**Write the states and moves from the requirement, not from the code.** A table copied from the code agrees with its bugs, and finds none of them. Where the requirement doesn't say what a move does in a state, ask; don't try it out and write down what happened.

- `moves` gives each operation, for every state, the state it changes to, or `refused`. `validate` refuses a move that leaves a state out, since silence could mean forbidden or forgotten.
- A move that is allowed keeps its step's own `expect`. One that must be refused gets `refused` as its whole expectation, so it includes what the step's driver requires, such as `$.exit_code`. When the application accepts it, that is a counterexample, such as `step 2 (ship in state cancelled, where it must be refused)`. The same move accepted in another state is another counterexample.
- A refused move leaves the state as it was, so a read after it must still show the old one. A move that is refused and changes the state all the same is caught there.
- `reads` gives each operation that shows the state the path to it, `fact`, which must equal the state's name as text. A read before any move expects `start`.
- With the argument `key`, each key has a state of its own. Without it there is one thing, and every move and read has to act on the same one.
- The template still runs once as written, so each move must be accepted there. When no single thing can go through them all, such as an order that is either shipped or cancelled, use `key` and give the template's steps different ones.
- A move, a write or a delete can be an `http.burst` whose copies all send the same request. A burst of different requests has no single effect a model could give it, so `validate` refuses it there (DSC-05); leave it among the `operations` of a sequence without a `model`.
- A move is one plain call: its step has no `save`, `as`, `repeat`, `retry`, `eventually`, `consistently` or `never`.

The entry's line `searched 4 of 4 states and 12 of 12 moves` says how much of the table the sequences tried. A state is searched when a read ran in it. A move in a state is searched when it was the catch, or when a read of the same thing follows it before the state changes again. Only generated sequences that ran to a pass or a catch count, up to the catch. Whatever wasn't searched is listed as `not searched`, and the run is inconclusive (exit 2): give the sequences more steps or more `budget.cases`, or fewer keys.

### Screens and pages

A generated row or sequence of a terminal program or a web page reaches screens no one wrote a step for, so give each step that reads the screen or the page, beside what the step is about, the claims that hold on any screen:

- on `cli.screen`, `excludes: { $.text: "\uFFFD" }`: a replacement character is text the program cut or decoded wrongly. Put `at_least: { $.settled_ms: 200 }` beside the read's claims, so it judges the screen once the program has stopped drawing, not a frame in between: a reply the next prompt overwrites is on the screen for the moment between the two writes, and a read that catches that moment passes ([Terminal programs](../reference/drivers/programs.md#terminal-programs));
- on `browser.page`, `length: { $.failed_requests: 0, $.console_errors: 0 }`: both lists grow for the life of the handle, so a request that failed, or an error the page logged, after any earlier step shows ([Browser checks](../reference/drivers/browser.md)).

In a sequence, make that read an operation of its own, so the generator puts it after any act, and give it `eventually` with the time a person would wait, so a state the screen or page must leave, such as a status saying it is saving, fails when it stays:

```yaml
# proctor/specs/ui.yaml: UI-001 opens the page in its setup; load, save and reset are clicks
# ... UI-001's setup and its load, save and reset steps
      - id: look
        do: web.page
        on: page
        with: { selectors: { status: "#status" } }
        eventually: { within: 3s, every: 100ms }
        expect:
          equal: { $.selectors.status.count: 1 }
          excludes: { $.selectors.status.text: Saving }
          length: { $.failed_requests: 0, $.console_errors: 0 }
```

```yaml
# proctor/discovery.yaml
sequences:
  - id: UI-SEQ
    from: UI-001
    operations: [load, save, reset, look]
    length: { min: 1, max: 10 }
```

A failure such a read finds shrinks to the fewest steps that reach it, such as `reset, save, look` for a save that the server refuses after a reset.

## Faults

`faults` checks what the application does when a service it calls fails, with the fakes' own `fail` and `respond` operations ([Faults and answers](../reference/drivers/fakes.md#faults-and-answers)). For each fault, and each scenario or table case its `scenarios` names, `proctor discover` runs that scenario once with one step added at the start of its `steps`, after its setup:

```yaml
# proctor/discovery.yaml
faults:
  - id: avatars-down
    driver: avatars
    fail: { route: avatar, status: 503 }
    scenarios: [USR-001, USR-002]
    expect: pass
  - id: avatars-down-noticed
    driver: avatars
    fail: { route: avatar, status: 503 }
    scenarios: [AVT-001]
    expect: fail
```

```yaml
# the step added first to USR-001 for avatars-down
- { id: discover-fault, do: avatars.fail, as: discover_fault, with: { route: avatar, status: 503 }, expect: { equal: { $.active: true } }, save: { discover_fault_mark: $.last_seq, discover_fault_id: $.id } }
# and the step added first to its cleanup
- { id: discover-fault-fired, do: avatars.received, with: { after: "${discover_fault_mark}", where: { $.fault_id: "${discover_fault_id}" } }, expect: { present: [$.count] }, eventually: { within: 1s } }
```

The steps' ids, the handle and the saved values get `-1`, `_1` and so on when the scenario already uses them. Every check of the drivers but EXE-07 still runs ([How a run goes](#how-a-run-goes)), so arguments the fake refuses, such as a `fail` with status 200 (FAKE-01), or an operation the fake's mode doesn't have, discard that run with the fake's reason. Faults run one at a time, each in a scenario of its own, and the fault lasts until that scenario ends. So a scenario that sets a `fail` or `respond` of its own on the fault's target can't take the fault, and validation refuses it when both must be active at once (DSC-06).

Before the first fault on a scenario, Proctor runs the scenario once as it is, without any fault: the control. A fault's run is judged only when its control passed, since a scenario that fails on its own says nothing about the fault; otherwise the run isn't made, and is `not_run` and inconclusive, with the control's failure as the reason.

The step added to the cleanup reads what the fake recorded with this fault's `fault_id`, the requests, calls or mail it changed, so a fault or answers the scenario sets itself never count as it ([Fakes](../reference/drivers/fakes.md#faults-and-answers)), whether the scenario passed or failed. A run in which the fault never fired, such as one on a route the scenario never calls, is `unexercised`, and the result inconclusive: the scenario never met the fault, so its result says nothing about it. A run in which the fault fired is judged by `expect`:

| `expect` | The scenario passes | The scenario fails an assertion of a step |
|---|---|---|
| `pass`: the application must still do what the scenario claims | as expected | counterexample: the application didn't tolerate the fault |
| `fail`: the scenario must notice the fault | counterexample: nothing the scenario checks noticed the fault | as expected |

A run that leaves state behind is a counterexample whatever `expect` says ([State left behind](#state-left-behind)). A run that gives ERROR, isn't run, fails without a failing assertion of a step (such as a scenario whose approved transcript the added step changes), has a cleanup that doesn't pass, after which an environment invariant errors, or whose read of the fake didn't pass is discarded, never a counterexample, and makes the result inconclusive; so does a campaign in which no run passed or failed. Faults aren't shrunk.

## Expectations

`expectations` lists scenarios whose expectations Proctor tests against the application as it is, to find an expectation that checks nothing: one the scenario still passes with after it is changed, so a defect that changed that value would pass it too. `proctor mutate` changes the application and asks whether a scenario notices ([Mutation testing](mutation-testing.md)); `expectations` changes the scenario and asks whether the application, unchanged, still passes it.

```yaml
# proctor/discovery.yaml
expectations: [USR-001, USR-002]
```

For each scenario, in the list's order:

1. Proctor runs it once unchanged. When it doesn't pass, no change to it can be judged: each of its expectations is `inconclusive`, with the failure as the reason, and nothing else of it runs.
2. For each assertion of its `steps`, in the order the specification writes them, it writes the scenario's specification, in the copy only, with that one assertion's expected value changed, keeping its matcher and path, runs `validate` on the copy, and runs the scenario from it against the same instance, with its setup and cleanup, as `proctor run --only` would. It then puts the specification back as it was, before the next change. The specifications in your working tree are never written.
3. The changed run is judged: the scenario passed, so the expectation `checks_nothing` (exit 1); the changed assertion failed in its step, and no step before it failed, so it is `killed`, unless every count meets the expectation as written ([Expectations nothing shows can fail](#expectations-nothing-shows-can-fail)); anything else, such as another assertion failing first, an ERROR, a cleanup that didn't pass or state left behind ([State left behind](#state-left-behind)), is `inconclusive`, with the reason.

| Matcher | The change |
|---|---|
| `equal`, `unordered` | a number moves up by one, a text gets `~` added at its end, `true` and `false` swap, `null` becomes the text `~`; in a list the last element, and in an object the last key's value, changes the same way, and an empty list or object gets an element `"~"` |
| `contains`, `keys` | the text, or each text of a list as a claim of its own, or the last key of `keys`, gets `~` added at its end |
| `matches` | text that every match has to contain gets `~` added at its end, as `contains`'s text does: the last such text, so `.*hello.*` becomes `.*hello~.*`, and one in each alternative, so `^(created\|refused)$` becomes `^(created~\|refused~)$`. A part that may be left out, under `?`, `*` or `{0,n}`, isn't such text, so `^ok( done)?$` becomes `^ok~( done)?$`. Without such text, a set of listed characters counts as text, so `[0-9]+` becomes `(?:[0-9]~)+`. A pattern with neither, such as `.+`, `^(ok\|.+)$` or `\S+`, which only says what isn't there, becomes `(?:p).`, without its `^` and `$`, which needs one more character than the original matched. When the scenario still passes, the pattern `checks_nothing` if it takes any text without spaces, short or long, as those do; one that refuses some, such as `^.{1,10}$`, `^[^0-9]+$` or `^[^\x00-\x1f]+$`, is `not_mutated`, since the change can't show whether it checks anything. A set that holds the line break, such as `[\s\S]+` or `[^x]+`, needs one more character of any kind, a line break too. A `${...}` in the pattern is text and stays the reference it is, so `r-${run.id}` becomes `r-${run.id}~`. The report shows the changed pattern as Go writes it back, such as `(?-s:.*hello~.*)` |
| `at_least`, `count` | the bound, or `is`, moves up by one |
| `at_most` | the bound moves down by one |
| `length` | a whole length moves up by one; in a range, each bound is a change of its own: `at_least` up by one and `at_most` down by one. `at_least: 0` isn't changed but `checks_nothing`, since no list has fewer than 0 elements, and `at_most: 0` is `not_mutated`: write `length: 0`, which says the same and can be tested |
| `any` | each claim of the list changes as `equal`'s value does: the last key's value of a claim that is a mapping, or the claimed value itself |
| `present`, `absent` | `not_mutated`: neither has a value to change while keeping the matcher |
| `none`, `excludes`, `differs` | `not_mutated`: each names what must not be there, and the application shows a changed value no more than the written one, so a change that still passes says nothing |

Never steps aren't changed either: their `expect` says what must never hold, so each of their assertions is `not_mutated`. Neither is a value written as a `${...}` reference, such as a bound on a saved number, which the specification holds no value of; nor a change `validate` refuses on the copy, such as an `at_least` raised above the same path's `at_most`, which no run could pass, or the drivers' checks refuse when the run starts, such as an http read whose expected status changes from 404 to 405, which no longer counts as reading the state an earlier act changed (EXE-07). Each of them is listed as `not_mutated`, with the reason, and doesn't change the exit code; when there are any, the `RESULT` line gives their number, such as `RESULT: NO COUNTEREXAMPLE (exit 0, local, non-authoritative; no change could test 2 expectations)`. Setup and cleanup steps aren't listed: they prepare and undo what a scenario checks, not what it claims.

A change gives evidence only about the value the run met. `checks_nothing` on `at_least: 0` or `matches: ".+"` says the claim is looser than what the application does: tighten it to what the application must do, or remove it. On an exact claim it says more: the assertion's step doesn't decide the scenario, or the claim reads a value the application doesn't set. Read each one before you change a specification, and never change an expectation to make a run pass.

`validate` refuses a scenario that isn't in a listed specification, one listed twice, and an empty list (DSC-09). A table's case isn't taken: its expectations are its table's `expect`, shared by every row, so changing them for one case would say nothing about the others. The results are reported, but not replayed or promoted: each names the scenario, step and assertion, which are already in a specification.

### Expectations nothing shows can fail

A changed expectation that fails shows that the value is close to the one expected, not that the expectation as written can fail: `at_least: 0` on a count of 0 fails once it is `at_least: 1`, but a count is never below 0. So when every count (0 and each whole number above it) meets the expectation as written, and the value is one, or a fraction above 0 for a bound, it is `not_mutated`, not `killed`. This happens to an `at_least` of 0 or less, and to a `matches` on a number that every whole number matches, such as `.+`. Proctor can't tell a count from a value that can be negative, such as a balance, so it doesn't call the expectation a defect: for a count, raise the bound or remove it; for a balance, keep it. A bound above 0, one whose value was negative, an `at_most`, which any larger number breaks, and a pattern on text, which `validate` already refuses when it matches empty text (EXE-12), can fail, so they are `killed`. Proctor knows no other limit of your values: `at_most: 100` on a percentage of 100 is `killed` too, though nothing exceeds it.

## Comparing with a reference

`differential` runs the same cases against the application and a reference, such as the build of the base commit, and reports where their facts differ:

```yaml
# proctor/discovery.yaml
differential:
  reference: { environment_var: { APP_IMAGE: sample-app:base } }
  compare: [$.status, $.body.data.name]
  cases: [USR-T01]
```

1. Make `up` start another build when one of its environment variables says so, such as an image the sample's `up` starts instead of building one when `APP_IMAGE` is set ([examples/sample](../../examples/sample/README.md#discovery)). The variables are your environment's own: `validate` refuses a `PROCTOR_` name, since Proctor sets those for each instance itself (DSC-07).
2. `proctor discover` starts a second copy of the working tree with its own instance number, so `instances.max` must be at least 2 ([Parallel instances](parallel-instances.md#allow-more-than-one-instance)); it takes both numbers together, [waiting](parallel-instances.md#when-no-number-is-free) while other runs hold them, and runs `up` there with the reference's variables added, before the first case runs and before `budget.wall` starts counting; both instances stay up for the whole run. The reference's logs are `discover-reference.up.log` and `discover-reference.down.log` in its instance's folder. When its `up` fails, discover stops with an error (exit 2).
3. For each table `differential.cases` names, it runs the generated rows of `cases` that ran to a pass or a failure, the same rows from the same seeds, against both instances, 25 at a time. The table's own rows aren't compared.
4. For each step of a case's `steps` that gave a fact on both sides, in order, it reads each `compare` path from both facts. The first path that holds a value on one side and nothing on the other, or values that differ as `equal` compares them, is the case's difference; a path with `[*]` compares every value it reaches. A failing step is compared like a passing one.
5. Cases that differ at the same table, step and path are one counterexample, shown by the simplest of them, chosen as for `cases` ([How a run goes](#how-a-run-goes)), and listing the others under it. The case is shrunk as a counterexample of `cases` is ([Shrinking](#shrinking)), keeping a try only when it differs at the same step and path, and nowhere the original row didn't.

A comparison is evidence only as far as the reference is independent of the code it checks. A reference that shares code with the path under test, such as the same library, a build of the same branch or a copy of the same function, gets a shared bug wrong the same way, so `same` proves nothing about that code: the result looks clean and isn't. Pick a reference that shares none of it: an implementation of the rule written apart from the application, small enough for its owner to review by reading, or a release built before the code under test was written. A previous release, such as the base commit's build, is a regression baseline, not a judge of correctness: a difference says the behaviour changed, not which side is right. Proctor doesn't check what `up` started for the reference, so a reference `up` that ignores its variables starts the application twice and every case is `same`; have it log which build it started, and read that log.

Each side runs with a run id of its own, and `${uuid.<label>}` gives each side its own value, so a fact holding one, such as a name made with `${run.id}`, differs on every case: compare paths that don't hold such values.

A case that gives ERROR, isn't run, fails for a reason no step, invariant or log line shows, or has a cleanup that doesn't pass on either side, or after which an environment invariant errors or FAILs, is `unjudged`, and so is one in which no step gave a fact on both sides; one that left state behind also stops every later run ([State left behind](#state-left-behind)). A case the checks refuse is discarded. A table is inconclusive when no case of it was compared, when one was `unjudged`, whatever `max_discard` says, when more of its cases were discarded than its `max_discard` in `cases` allows, or when `budget.wall` ran out before every case was compared. The values the report shows are each fact's JSON text, with every secret Proctor knows hidden.

## Catalogue checks

A campaign's `catalogue` lists requirements in words, each with the scenarios, tables, table cases and environment invariants that check it ([Catalogue](../reference/discovery.md#catalogue)). `proctor validate` refuses an entry whose `checked_by` is empty, names a mutant, which is a defect a check must catch rather than a check, or names something no listed specification or `proctor.yaml` has (DSC-08). `proctor discover` then shows whether each requirement was checked in this run:

```yaml
catalogue:
  - id: P-01
    requirement: a user's name is at most 100 characters
    checked_by: [USR-T01, USR-005, users-clean]
```

1. Before anything else, it runs every scenario and table case the catalogue names, and every case of each table it names, once, in one run in the copy, as `proctor run --only` would; a table means its rows in the specification, not generated ones. The environment invariants are checked around those scenarios, as in a run.
2. Each check is `passed`; `failed`, with the failing assertion and, for a table, its case; `discarded`, with the reason, when it gave ERROR, failed without a failing assertion of a step, or after it an environment invariant errored or didn't hold, which `proctor run` reports already; or `not_run`, such as a scenario that ran after another left state behind ([State left behind](#state-left-behind)). A table passes only when every case passed. An invariant passes when it held before the first scenario and after every one that ran; it fails when it didn't hold, before the first scenario or after one, also when another invariant was already failing; and it is `not_run` when the run ended, such as at `budget.wall`, before the invariants were checked after a scenario that ran.
3. An entry with a failed check is a `counterexample` (exit 1): the requirement and what the application does disagree. An entry is `checked` only when every check it names passed. One with a pass, no failure and a check that was discarded or not run is `partly_checked`: the requirement held as far as it was checked, so get the other checks to run. One none of whose checks ran to a pass or a failure is `drift`: nothing checked the requirement in this run. Either makes the run inconclusive (exit 2), and `inconclusive` names each check that didn't run to a pass, with the reason.

The terminal prints each entry under `catalogue`, in capitals by its result, with a line for each check; the report's `catalogue` gives every field ([The discover report](../reference/reports.md#the-discover-report)).

### Writing a catalogue

An agent proposes entries and a code owner approves them, as for any change to `proctor/`:

1. The agent reads the requirements, such as the documentation and the issues, and writes one entry for each requirement a specification already checks, in the requirement's own words, with the checks that hold it.
2. It runs `proctor validate` and `proctor discover`, and gives the code owner each entry with its result, and each requirement it found that nothing checks yet.
3. The code owner approves the entries through the pull request. `proctor diff` lists a removed entry as `discovery_removed`, and a `checked_by` that lost a name or a changed `requirement` as `discovery_bound_narrowed`, both weakenings ([proctor diff kinds](../reference/diff.md#proctor-diff-kinds)).

## Reading the result

| Exit | Result | When |
|---|---|---|
| 0 | `no_counterexample` | every part of the campaign ran, found nothing, and was conclusive |
| 1 | `counterexample` | at least one counterexample of `cases` or `sequences`, a checkpoint's catch, an implication's counterexample, a fault's counterexample, an expectation that checks nothing, a difference from the reference, or a catalogue entry with a failed check, whatever else happened |
| 2 | `inconclusive` | no counterexample, and the run can't say the campaign was searched: `budget.wall` ran out; a run read a credential or secret in the application's log outside every scenario's window; a run left state behind; a generated row or sequence was `unjudged`, whatever `max_discard` says; the checks refused more of a table's distinct generated rows than its `max_discard` allows; a table and seed, or a table whose every possible row was to run, ran no generated row to a pass or a failure, whatever `max_discard` says; a `required` class wasn't exercised; a checkpoint wasn't checked after every step; an implication was `unexercised`, or a scenario or case it is on gave neither a pass nor a failure, or failed only on the application's log; a sequence entry wasn't run, or it or a seed of it ran no sequence to a pass or a catch, or an outcome of its `must_see` was `unexercised`, or a state or move of its `model` wasn't searched; a fault's run was discarded, `unexercised` or not run because its scenario didn't pass without the fault, or none passed or failed; a scenario of `expectations` didn't pass unchanged, has no expectation in its steps, or a run with an expectation changed was inconclusive; a `differential` table is inconclusive; or a catalogue entry is partly checked or drift |
| 2 | `error` | `prepare`, `up` or `down` failed, the reference's included, or what the campaign runs couldn't run |
| 3, 4 | `invalid`, `integrity_violation` | as `validate`, a refused flag or configuration, or a configuration the drivers refuse when they start; and 4 when a later run is refused for an integrity violation, whatever else happened ([How a run goes](#how-a-run-goes)) |

`max_discard` limits only the rows the checks refused before they ran. A table without it has no limit on them, but a seed of it whose every row was discarded is still inconclusive.

For unjudged rows, the terminal and the report's `inconclusive` give their number and the first one with its cause, such as:

```text
INCONCLUSIVE  table ANS-T01: 5 of the 18 distinct generated cases gave neither a pass nor a failure, so the run says nothing about them; the first, gen-1-3: ERROR at verification step ask: GET /n/40: request failed: Get "http://127.0.0.1:8080/n/40": context deadline exceeded; add its row to the table and run proctor run to see whether the application or the environment is at fault
```

The terminal lists the first 10 with their rows, or their steps for a sequence, and the report each one in `unjudged_cases`. When the application is at fault, fix it and keep the row in the specification; when the environment is, such as a time limit too short for a busy machine, fix that and run `discover` again.

The summary line, the report's `summary`, which the terminal prints above `RESULT:` with its first letter in capitals, such as `Found no counterexample in …`, says what was searched and nothing more, with a part for each part of the campaign, in the order the list at the top of this page gives, each after a semicolon, such as `found no counterexample in 58 generated cases that ran, from seeds 1, 2, 3; ran 3 of 3 scenarios with a fault: 3 as expected, 0 counterexamples, 0 unexercised`. In place of the seeds, a part says `every possible case` or `every possible sequence` when [all of them were tried](#every-possible-case). That is a claim about the declared bounds only: no result is a claim that the application is correct. When the run stops before any part gives a result, such as when `up` fails, the summary line is `no part ran:` and the first reason the run is inconclusive, such as `no part ran: the up script exited 1; see …/discover.up.log`. Each table lists, per seed or for every possible row, the rows requested, generated, duplicate, discarded, unjudged when any were, run (passed and failed) and not run, each `required` class as exercised or not, and its first discarded and unjudged rows with their reasons; each other part lists its own results; `--json` and `--report` give every field ([The discover report](../reference/reports.md#the-discover-report)).

## Replaying and promoting

`--replay REPORT` runs again each counterexample of `cases`, `sequences`, `faults` and `differential` that the report of a run of `proctor discover` holds, exactly as the report captured it, without generating anything; the seed only regenerates, the captured counterexample is what replays. It runs no other part of the campaign, and refuses the report of a replay, which holds that replay's results rather than counterexamples (exit 3):

- A row runs twice, the original and the shrunk one, files included, and `reproduces` when the counterexample's assertion is among those it fails.
- A sequence runs its shrunk step list and then its original one, composed from the template as it is now, prefix by prefix when the catch is an invariant's, and `reproduces` when the catch is among its failures.
- A fault runs its scenario again with the step the campaign's fault adds, which must be the one the report captured, and `reproduces` when it is a counterexample again, failing the captured assertion when the report holds one.
- A difference runs its original and shrunk rows on both sides again, which starts the reference too, and `reproduces` when the same step and path is among those where it differs.

Each run is otherwise `does_not_reproduce`, or `discarded` with the reason. It is `discarded`, never `does_not_reproduce`, when nothing judged what the report captured, so it can't be told whether it still fails (feature `discover.replay_captured`): the table, scenario or configuration no longer has the step or invariant, that no longer makes the claim, the configuration no longer has `app_logs` to judge a log line, the campaign no longer compares the path, or another assertion failed first, so the step, or for an invariant or a log line any step, didn't run or ran after an act that was skipped. A counterexample reproduces when either of its runs does, so a fix that makes only the shrunk row pass still leaves it reproducing; it is discarded when none reproduces and one was discarded. Replay exits 1 when any counterexample reproduces, 2 when one was discarded or wasn't replayed, and 0 otherwise. The summary says, for each kind, how many were replayed, how many reproduce and how many of those only with the original row or steps, and how many were discarded. A checkpoint's catch, an implication's counterexample, an expectation that checks nothing and a catalogue entry aren't replayed or promoted: the report names the scenario, step and assertion, which are already in a specification.

A report is input from whoever wrote it, so replay checks it against the campaign before it runs anything. It refuses the report (exit 3) when a table, sequence, template, fault or scenario isn't an id, a case isn't an id discover generates (`gen-<seed>-<n>` or `gen-all-<n>` for a row or a difference, `seq-<seed>-<n>` or `seq-all-<n>` for a sequence), or a `specification` isn't a clean path inside the repository. It discards a counterexample, with the reason, when its `specification` isn't the one that holds its table or template now; when a file isn't the file discover writes for one of the table's file columns, `environments/discover-<case>-<column>.<ext>` beside the column's `from`, or a file column has none; when a sequence names an entry the campaign doesn't have, another template, or a step outside the entry's `operations`; and when a fault isn't one of the campaign's, doesn't name the scenario, or has another `expect` or step than the campaign's fault gives.

`--promote DIR` writes each counterexample, after a run or a replay, to a file in `DIR`. `DIR` must be outside the repository and another repository's protected paths ([Output folders](../reference/cli.md#output-folders)), and new, which Proctor creates with mode 0700, or an empty folder of yours that only you can write; anything else is refused before the run starts (exit 3). Every file goes straight into `DIR`, and a name that would put one anywhere else is refused. After a run, each counterexample's shrunk row or steps are promoted; after a replay, only the counterexamples that reproduce, with the shrunk row or steps when they reproduce and the original ones when only those do.

| Counterexample | File | What it holds |
|---|---|---|
| a row of `cases` | `<case>.yaml` | the `specification`, the `table` and the row, ready to paste under its `rows`; a file cell's file is written beside it as `<case>-<column>.<ext>`, and the report says where it goes under `proctor/` |
| a sequence | `<case>.yaml` | a scenario to paste under its specification's `scenarios`: the template with its id, name and steps replaced by the promoted list |
| a fault | `fault-<fault>@<scenario>.yaml` | the `specification`, `scenario`, `fault`, `expect` and the `step` added first |
| a difference | `differential-<case>.yaml` | the row, in the same form as a row of `cases` |

```yaml
specification: proctor/specs/users.yaml
table: USR-T01
rows:
  - [gen-2-17, aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa]
```

Proctor then reads each file back and runs it again from the file, without the generator, a difference on both sides, and reports whether it `reproduces`. A promoted sequence is also validated within its specification, and the report lists each finding on it, such as EXE-07 for a sequence that ends on an act.

Each promoted file is a candidate, which a code owner reads before anything goes into a specification:

- A row: give it a case id of the table's own, and paste it under the table's `rows` when the application is meant to pass it, which keeps the failure in the suite until the application is fixed.
- A sequence: fix each `validate` finding, such as adding the read that checks a last act, then add the scenario.
- A fault: copy the scenario with the step first, add a later step that reads the fault from the fake, such as `received`, as EXE-07 asks of the act once it is in a specification, and write the expectations that say what the application must do then.
- A difference: decide which side is right, and add an expectation that says so.

Never change a table's `expect` or a scenario's expectations to make a counterexample pass: a counterexample says the application and the agreed behaviour disagree, and only the people who own the agreement decide which one is wrong.

## Flags

`proctor discover`'s flags, and the progress lines it writes on stderr, are in [Commands and flags](../reference/cli.md#commands-and-flags). It is refused, with exit 3, when `CI` or `GITHUB_ACTIONS` is set, with `--authoritative` (OD-15), and when `proctor.yaml` gives no `discovery` or no `environment`.
