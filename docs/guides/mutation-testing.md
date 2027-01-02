# Mutation testing

`proctor mutate` checks that your specifications catch defects you declare. Each mutant is an exact text edit of the application; the [environment scripts](environments.md) `proctor run` uses build and start the changed copy, and Proctor runs the scenarios against it. A mutant is killed when at least one scenario FAILs. The mutants of a [proof](../reference/proofs.md#mutants) stand in the proof itself, and `proctor prove --mutate` runs them.

In short:

1. Make `up` build and start the copy it runs in, not an application already running ([How mutate runs the environment's scripts](#how-mutate-runs-the-environments-scripts)).
2. Write mutants in `proctor/mutants.yaml`, each an exact edit of the application, with the scenario, step and check meant to catch it in `killed_by`, and name the file under `mutation` in `proctor.yaml`.
3. Run `proctor validate`, which checks that every edit applies, then `proctor mutate`.
4. For each mutant that survives, add or tighten a scenario until it is killed ([The HTML report](#the-html-report)).

```yaml
# proctor/proctor.yaml
environment:
  prepare: env/prepare.sh
  up: env/up.sh
  down: env/down.sh
mutation:
  mutants: mutants.yaml            # under proctor/, so it is protected like the specifications
```

`mutation` holds only `mutants`; `mutate` starts each copy with the `environment` scripts, which `proctor.yaml` must give (exit 3, ENV-08). How each copy starts is under [How mutate runs the environment's scripts](#how-mutate-runs-the-environments-scripts).

```yaml
# proctor/mutants.yaml
- id: M-01
  title: Create answers 200 instead of 201
  edits:
    - file: internal/handlers/users.go
      find: "w.WriteHeader(http.StatusCreated)"
      replace: "w.WriteHeader(http.StatusOK)"
- id: M-02
  title: Only the second greeting changes
  killed_by:
    - { scenario: GRT-002, step: read, check: equal $.body_text }
  edits:
    - file: labels.go
      line: 8
      find: "\treturn \"hello\"\n"
      replace: "\treturn \"bonjour\"\n"
```

Writing mutants:

- `id` takes the form a scenario's id does: 1 to 128 letters, digits, `.`, `_` and `-`, starting with a letter or digit, in either letter case. It can't be `baseline`, in any letter case, the name of the unchanged copy, and two ids can't differ only in letter case, since a case-insensitive file system, which holds each copy's logs, and a script that lower-cases `PROCTOR_MUTANT` would take them for one (MUT-01).
- `find` must be unique in the file, or appear exactly `count` times (default 1), and every occurrence is then replaced. Proctor never picks one of several matches: any other number of matches is an ERROR, "the edit didn't apply: found N times, expected M", never a kill. Make `find` long enough to be unique.
- To change one of several identical blocks, give `line`, the 1-based line where that block's `find` starts (it may span lines). If `find` doesn't start on that line, the mutant is an ERROR, "find not at line N", never a silent change somewhere else. `line` can't be combined with a `count` other than 1.
- An edit without `replace` deletes `find`; `replace: ""`, which says the same, is refused (MUT-01) with that advice.
- Several edits of one file apply in the order written, and each is located in the original file, before any edit; edits that overlap are an ERROR.
- `proctor validate` applies each mutant's edits to the files as they are, without running anything, and refuses (exit 3, MUT-01) a `find` found another number of times than `count`, one that doesn't start at its `line`, and edits that overlap, so a code change that breaks a mutant shows before `proctor mutate` runs. A finding several mutants share, such as a `killed_by` naming a scenario, step or check that was renamed, is one line that ends with their count and ids.
- An edit's `file` is repository-relative, a regular file tracked by Git or untracked and not ignored, and never under the `proctor/` folder: a mutant can't edit the specifications, Proctor's configuration or the environment scripts, nor `.github/`, CODEOWNERS, `.gitattributes`, `.gitmodules` or `.lfsconfig` (MUT-01). It may edit a file `protected_paths` lists outside `proctor/`, such as a `compose.yaml` that sets a security option the specifications check: the edit lands only in the mutant's copy, never in your file, and shows whether the suite catches the setting going wrong.
- `killed_by` names what is meant to catch the mutant: a scenario, or a step of it, or one check of that step ([Name what must catch a mutant](#name-what-must-catch-a-mutant)). Without it, any scenario that fails kills the mutant.
- Proctor copies the files `git ls-files -co --exclude-standard` lists into a fresh 0700 folder under `$TMPDIR` for the baseline and each mutant, without `.git` and without ignored files; a listed symbolic link refuses the run. A mutate run takes one [instance](environments.md#logs-numbers-and-what-is-left-running) number for its length, as `proctor run` does, [waiting for one](parallel-instances.md#when-no-number-is-free) while other runs hold them all, so it never shares a copy with a run started meanwhile: `up` and `down` get `PROCTOR_INSTANCE`, `PROCTOR_INSTANCES` (1), `PROCTOR_INSTANCE_NAME`, `PROCTOR_INSTANCE_DIR`, the instance's own 0700 folder, which Proctor empties before each copy's `up`, and `PROCTOR_SHARED_DIR`, the checkout's [shared folder](environments.md#what-the-scripts-get), with `PROCTOR_RUN_DIR`, the run's own folder, for `up` only, and the [instance references](environments.md#instance-names-and-folders) take that instance's values. As in a [run](environments.md#logs-numbers-and-what-is-left-running), `up` and `down` run in a process group Proctor holds, and whatever they left in it is stopped after `down` and listed under the copy's `left_running`. When the instance's number was last used by a run that never ran its `down`, Proctor runs the environment's `down` first.
- An application that issues a credential each time it starts, and refuses the one before, needs the new one for each mutant. `up` and `down` also get `PROCTOR_ENV_FILE`, an empty file (mode 0600, in its own 0700 folder under `$TMPDIR`) where `up` can write `NAME=value` lines, one per line, such as `MY_APP_TOKEN=…` for an identity whose `token_env` is `MY_APP_TOKEN`. Once `up` succeeds, Proctor reads it and looks up every variable the binding names (`token_env`, a variant's `token_env` or `header_env`, a secret's `env`, a driver's `*_env`) there first, then in its own environment, and scrubs those values like any credential. A line that isn't `NAME=value`, a name set twice, a value with a carriage return or NUL, a file over 1 MiB or one replaced by a link makes the mutant an ERROR. The file is removed after `down`. Since the binding is read again for each mutant, `up` can also rewrite it for values that aren't credentials.
- The baseline (the unchanged copy) must pass, or no mutant runs (exit 2, or 3 when the configuration or the binding `up` wrote is refused, as `proctor run` would refuse it). The first `up` or `down` that fails or times out (`--up-timeout`, default 45m; `--down-timeout`, default 10m) stops the run, and the rest are `not_run`; a script past its timeout is killed with its whole process group. `--keep-going` goes on after a mutant's `up` that exits non-zero, never after one that times out or is interrupted, or after a failed `down`, which may have left containers or images behind. When a mutant's `up` that exits non-zero stops the run, the `Stopped:` line says to make the mutant build and start, or to run again with `--keep-going`; when one times out, it says to give `up` more time with `--up-timeout` or to leave the mutant out with `--mutants`. A run that found a survivor before it stopped still exits 1.
- Each script's output goes to a log file, never to the terminal: `prepare.log`, and `<id>.up.log` and `<id>.down.log` for the baseline (`baseline`) and each mutant, in the instance's folder, `$TMPDIR/proctor-instances/<name>/<number>/`, which the report names as `logs` and keeps until the number is used again; a script that fails names its log in the terminal, with its last 20 lines under its line, `prepare`'s included, and as `log_tail` in the report, secrets hidden as in a `run` ([Logs](environments.md#logs-numbers-and-what-is-left-running)). As each copy finishes, mutate writes one line on stderr, with its verdict, time and the scenarios that failed or the step of its first error, without values, since a later copy can still learn that one is a secret, and one every 15 seconds while a copy runs; `--no-progress` writes none.
- The report and the terminal show, for each scenario that failed, its first failing step and check: what was expected and what came back, with secrets and credentials hidden as in a `run` report (see [The mutate report](../reference/reports.md#the-mutate-report)). For a copy whose verdict is `error` after its scenarios ran, they show its first ERROR step, or the first scenario that didn't run, with its reason and message (`first_error`), so you needn't run the mutant again to find it.
- Write some mutants without reading the specifications, or have someone else write them, so the score measures the specifications rather than their fit to known defects. Each full image build takes time, so use `--mutants` to run a few while writing them, `--only` to run them against a few scenarios, as `run --only` picks them, and `--killed-by-only` to run fewer scenarios per mutant.

## Name what must catch a mutant

An entry of `killed_by` is one of these; one entry that fails is enough:

```yaml
killed_by:
  - USR-001                                                          # any failure of the scenario
  - { scenario: USR-002, step: read }                                # any failure of this step
  - { scenario: USR-003, step: read, check: equal $.json.email }     # a failure of this check
```

Name the check, or at least the step, where you can. A scenario that fails for any reason at all counts for `USR-001`, so its mutant can look killed while the check written for it checks nothing.

- `scenario` is a scenario's or a table case's id, and `step` the id of a step under its `steps`; in a table without `steps`, the row's one step is called `case`. Setup and cleanup steps can't be named, since their failure doesn't kill a mutant.
- `check` is the key of `expect` and the path below it, as the specification has them, with one space between them: the words a report starts a failed check with. A check you add above it changes nothing. A path with several claims under `any`, `none` or `count` has one name, and one of them that fails is enough. The checks of a `never` step fail only all together, so name the step.
- For a failed save, name the step. For an application log or a transcript, name the scenario.
- `proctor validate` refuses a step or check that isn't there and lists those that are, and an entry beside a wider one that covers it, such as a step beside its scenario (MUT-01).

When something failed and no entry of `killed_by` did:

| Seen | Verdict |
|---|---|
| everything `killed_by` names passed | `killed_elsewhere`, which counts as survived (exit 1): tighten the check it names, or correct `killed_by` |
| a scenario it names ended ERROR or didn't run | `error` (exit 2), since it might have caught the mutant |
| a step it names didn't run, for example since an earlier step failed first, ended ERROR, ran after an act that was skipped, or failed before the check was judged | `error` (exit 2), and the message names the step that failed first: plant a smaller defect that gets as far as the step, or name what fails first |

Proctor goes on with a scenario's reads after a step fails, so a named step can still fail after an earlier one, and that kills the mutant. The report then shows the named step's failure, not the first one. Feature `mutants.killed_by_step`.

## Harmless edits

An edit users can't notice, such as two lines a caller may get in either order, shows whether your specifications ask for too much. Declare it with `harmless: true`; it isn't needed, and most suites do without:

```yaml
- id: M-03
  title: The groups of a user come in another order
  harmless: true
  edits:
    - { file: internal/users/groups.go, find: "sort.Strings(names)", replace: "sort.Sort(sort.Reverse(sort.StringSlice(names)))" }
```

It turns the verdict round. `killed_by` can't stand beside it (MUT-01).

| Seen | Verdict |
|---|---|
| every scenario passed | `harmless` (exit 0) |
| the same scenario failed in two copies with the edit, and an unchanged copy then passed | `false_alarm` (exit 1), with what failed: loosen the check if it asks for more than users need, or, if users would notice the edit, remove `harmless` |
| a scenario failed with the edit, but not in the second copy, or the unchanged copy no longer passes | `error` (exit 2): the edit isn't shown to be the reason, so look for a scenario that fails now and then, or for something the copies share |
| no scenario failed, but one ended ERROR or didn't run | `error` (exit 2) |

So an edit that something catches takes up to three copies; one that passes takes one. The scripts' logs of the other two are `<id>+again.up.log` and `<id>+unchanged.up.log`, and the same with `down`. The report has one entry for the edit, with the time of all its copies. A harmless edit isn't in the mutation score, and under `--killed-by-only` it runs every selected scenario, and so does the baseline. Feature `mutants.harmless`.

## How mutate runs the environment's scripts

Mutate runs the scripts `proctor run` runs ([Start the environment from Proctor](environments.md#start-the-environment-from-proctor)), so one `up` builds and starts both the application and each mutant:

- `up` and `down` run from each copy, as if it were the repository: Proctor starts the copy's own copy of each script, the same file as yours since a mutant can't edit anything under `proctor/`, with the copy's folder as its working folder. An `up` that builds from the folder it runs in, or from a path relative to its own (`"$(dirname "$0")/../.."`), builds the mutant without a change. They get `run`'s variables for one instance, `PROCTOR_ENV_FILE`, and `PROCTOR_MUTANT` (`baseline` or the mutant's id) and `PROCTOR_MUTANT_DIR` (the copy's folder); they get no argument, as under `run`.
- The binding is read from `$PROCTOR_INSTANCE_DIR/binding.yaml` after each copy's `up`, so `up` can write another for each copy.
- An `up` that only writes the binding for an application already running, as the one `proctor init` writes, runs every copy against that unchanged application, so every mutant survives: mutate needs an `up` that builds and starts the copy it runs in.
- `prepare` runs once, before the baseline, from your repository, under the same lock as `run`'s and within `--up-timeout`, with `PROCTOR_INSTANCES` (1), `PROCTOR_SHARED_DIR`, `PROCTOR_RUN_DIR` and `PROCTOR_CHECKOUT` ([What the scripts get](environments.md#what-the-scripts-get)), so it can fill caches or pull images; its log is `prepare.log`. What it builds comes from the unchanged repository and serves every copy, so it never holds a mutant: build the application in `up`. A `prepare` that builds the application makes every mutant survive, since every copy then runs the unchanged build. Should `prepare` fail, no copy starts (exit 2).
- The copy has no `.git` and no ignored files, so an `up` that runs `git` or reads an ignored file, such as a local `.env`, fails on the baseline.
- As under `run`, Proctor marks the instance's number before each copy's `up` and clears the mark after a `down` that succeeds, so a run that takes the number after a mutate that was killed runs `down` first.

## Run each mutant against its killed_by

`proctor mutate --killed-by-only` runs each mutant that has `killed_by` against only those scenarios, and the mutants without `killed_by` against every selected scenario, as without the flag. A mutant with a short `killed_by` then costs its build and a few scenarios instead of the whole suite.

The baseline runs the scenarios the mutants will: when every selected mutant has `killed_by`, only the scenarios their `killed_by` lists name, in file order, so a scenario outside them, such as one that fails on a known bug, doesn't stop the run; when one has none, every selected scenario. The `Baseline:` line says which, and the report lists them as `selected.baseline_scenarios`. A mutant is still killed only by a scenario that passed on the baseline.

The verdicts mean the same: a mutant is killed only when something its `killed_by` names fails, and otherwise survives, which counts as it does without the flag. What the faster run gives up:

- It reports `killed_elsewhere` only for another step or check of a scenario `killed_by` names: a mutant only another scenario catches is `survived`, so a `killed_by` that names the wrong scenarios isn't pointed out. Run without the flag now and then to find those.
- It can't show that a scenario outside `killed_by` also catches the mutant.
- Each named scenario runs without the scenarios before it in the file, as `run --only` runs it. The baseline runs the scenarios of all the lists together, in order, so a scenario that passes only after others have run, which [environment invariants](specifications.md#environment-invariants) help find, can fail alone on a mutant and count as a kill.

`proctor diff` lists a removed mutant or harmless edit (`mutant_removed`), a changed edit, `killed_by` or `harmless` (`mutant_changed`) and a changed `mutation.mutants` or a removed `mutation` key (`mutation_changed`, `mutation_removed`) as weakenings, and a mutants file that one side can't decode as a list of mutants as `not_analysed`; an added mutant isn't a weakening. It also lists, as information and never as a weakening, each scenario or table case the change adds that no mutant names in `killed_by` (`scenario_kills_no_mutant`, [Information](../reference/diff.md#information)): a new scenario is shown to catch something only by a mutant it kills, so add one, with `killed_by` naming the scenario.

## The HTML report

`proctor mutants html` draws a report `proctor mutate --report` wrote as pages to open in a browser, so a long run can be looked at again without running it again:

```sh
proctor mutate --report /tmp/mutate.json
proctor mutants html /tmp/mutate.json --out /tmp/mutate-html --coverage /tmp/cover.txt
open /tmp/mutate-html/index.html
```

- `index.html` has the counts per verdict, the mutation score, the run time, Proctor's version, the scenarios `--only` named and whether `--killed-by-only` was given, the survivors (`survived` and `killed_elsewhere`) with links to them, and a table of the mutated files, those with survivors first. The score is the mutants a scenario caught (`killed` and `killed_elsewhere`) out of those and the `survived` ones; `error` and `not_run` mutants and [harmless edits](#harmless-edits) aren't in it. When the run had a harmless edit, the counts have two more columns, and each `false_alarm` is listed under a heading of its own.
- Each mutated file gets a page with its whole source and line numbers. A mutated line carries each mutant's verdict as a word, not only a colour, and under it the mutant's id, title, verdict and message, the scenarios that failed ("no scenario failed" otherwise) with the first failing check of each, its `killed_by`, the first error of a scenario that ended in one, links to the other files it changes, and a diff between the file's lines and what the mutant ran, where edits that touch the same lines are drawn as one. A control or bidirectional character shows as its code, such as `\u202e`. A mutant whose edit didn't apply in the run is listed at the top of its file's page. With `--coverage`, a Go text profile (`go tool covdata textfmt -i DIR -o FILE`, or `-coverprofile`), lines in blocks that never ran are greyed and marked "never ran". Profile paths are import paths, mapped to files through each `go.mod`'s module path. To get a profile from your scenarios, build the application with `go build -cover`, run it with `GOCOVERDIR` set, run the scenarios, and stop it with a normal exit (counters are written at `os.Exit` or when `main` returns, not on a kill).
- The pages are drawn from the repository the report names, as it is now. When a file a mutant changed is gone, or its sha256 isn't the one the run recorded, no page is written (exit 2), naming the mutant and the file: an edit elsewhere in the file can put the mutant's text in another function. Run `proctor mutate` again after a change.
- Each page is plain HTML that stands alone, with the stylesheet inline in one `<style>` element: no script, no other file, nothing loaded from the network, so it renders the same opened from disk. Its Content-Security-Policy is `default-src 'none'; style-src 'sha256-…'; img-src 'none'`, the hash computed from the same embedded stylesheet bytes the page holds, so only that `<style>` element applies and no `style=` attribute is used. All text, source code, titles, scenario ids and file names included, is escaped by `html/template`, and file pages are named `file-0001.html` and so on, never after their paths.
- `--out` must be outside the repository (exit 3: the pages hold its source code) and another repository's protected paths ([Output folders](../reference/cli.md#output-folders)), not a symbolic link, and new or empty unless `--force`, which replaces the pages in it, removes the file pages of an earlier report (`file-0001.html` and so on) that this one doesn't write, and leaves its other files. Each file is written with mode 0600 and the folder, when Proctor creates it, with 0700.
- The report must have `provenance.repository` and `edits` for each mutant (feature `mutants.html`); one without them is refused (exit 3).

## Drafting mutants with an agent

Proctor doesn't write mutants itself. To get a first draft, for an application in any language and for defects a person would actually ship, such as a missing permission check, a write that never happens or the wrong field returned, a coding agent can draft mutants for you. The draft is a suggestion: a person reviews it, and Proctor checks every edit before anything counts.

Give the agent the application's code but not `proctor/`, so its mutants test the specifications instead of fitting them, and ask for the format above, for example:

```text
Read the application's code, not the proctor/ folder. Write 20 mutants to
/tmp/draft-mutants.yaml in the format of docs/guides/mutation-testing.md.
Each mutant plants one defect a user or another service would notice:
a wrong status or field, a skipped permission check, a missing or extra
write, an error swallowed, a message not sent. Each `find` is copied
exactly from the file and is unique in it, or gives `line`. The changed
code must still build. Give each a title that says what breaks. Leave out
killed_by and anything that only changes style, logging or performance.
```

A good mutant changes what the application does, in a way a user or a caller could see; still builds, since a copy whose `up` fails stops the run; and isn't equivalent to the original, as a changed log message or an unreachable branch is. Then:

1. Read each mutant and drop those that don't fit; the agent can't tell a defect from a change that's equally correct.
2. Add the rest to the mutants file and run `proctor validate`, which refuses any edit that doesn't apply (MUT-01).
3. Run them with `proctor mutate --mutants <id>,<id>`, or all of them, and read each survivor: either a scenario is missing, or the mutant doesn't change behavior and should go, or stay as a [harmless edit](#harmless-edits).

The mutants file is under `proctor/`, so adding the draft needs a code owner's approval like any other protected change.
