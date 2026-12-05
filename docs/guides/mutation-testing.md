# Mutation testing

`proctor mutate` checks that your specifications catch defects you declare. Each mutant is an exact text edit of the application; the [environment scripts](environments.md) `proctor run` uses build and start the changed copy, and Proctor runs the scenarios against it. A mutant is killed when at least one scenario FAILs.

In short:

1. Make `up` build and start the copy it runs in, not an application already running ([How mutate runs the environment's scripts](#how-mutate-runs-the-environments-scripts)).
2. Write mutants in `proctor/mutants.yaml`, each an exact edit of the application, with the scenarios meant to catch it in `killed_by`, and name the file under `mutation` in `proctor.yaml`.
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

`mutation` holds only `mutants`, and needs `environment`: a `mutation` without it is refused (exit 3, MUT-01). How each copy starts is under [How mutate runs the environment's scripts](#how-mutate-runs-the-environments-scripts).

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
  killed_by: [GRT-002]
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
- Several edits of one file apply in the order written, and each is located in the original file, before any edit; edits that overlap are an ERROR.
- `proctor validate` applies each mutant's edits to the files as they are, without running anything, and refuses (exit 3, MUT-01) a `find` found another number of times than `count`, one that doesn't start at its `line`, and edits that overlap, so a code change that breaks a mutant shows before `proctor mutate` runs. A finding several mutants share, such as a `killed_by` naming a scenario that was renamed, is one line that ends with their count and ids.
- An edit's `file` is repository-relative, a regular file tracked by Git or untracked and not ignored, and never a protected input: a mutant can't edit the specifications or Proctor's configuration.
- `killed_by` names the scenarios meant to catch the mutant. If only other scenarios fail, the verdict is `killed_elsewhere`, which counts as survived.
- Proctor copies the files `git ls-files -co --exclude-standard` lists into a fresh 0700 folder under `$TMPDIR` for the baseline and each mutant, without `.git` and without ignored files; a listed symbolic link refuses the run. A mutate run takes one [instance](environments.md#logs-numbers-and-what-is-left-running) number for its length, as `proctor run` does, so it never shares a copy with a run started meanwhile: `up` and `down` get `PROCTOR_INSTANCE`, `PROCTOR_INSTANCES` (1), `PROCTOR_INSTANCE_NAME`, `PROCTOR_INSTANCE_DIR`, the instance's own 0700 folder, which Proctor empties before each copy's `up`, and `PROCTOR_SHARED_DIR`, the checkout's [shared folder](environments.md#what-the-scripts-get), and the [instance references](environments.md#instance-names-and-folders) take that instance's values. As in a [run](environments.md#logs-numbers-and-what-is-left-running), `up` and `down` run in a process group Proctor holds, and whatever they left in it is stopped after `down` and listed under the copy's `left_running`. When the instance's number was last used by a run that never ran its `down`, Proctor runs the environment's `down` first.
- An application that issues a credential each time it starts, and refuses the one before, needs the new one for each mutant. `up` and `down` also get `PROCTOR_ENV_FILE`, an empty file (mode 0600, in its own 0700 folder under `$TMPDIR`) where `up` can write `NAME=value` lines, one per line, such as `MY_APP_TOKEN=…` for an identity whose `token_env` is `MY_APP_TOKEN`. Once `up` succeeds, Proctor reads it and looks up every variable the binding names (`token_env`, a variant's `token_env` or `header_env`, a secret's `env`, a driver's `*_env`) there first, then in its own environment, and scrubs those values like any credential. A line that isn't `NAME=value`, a name set twice, a value with a carriage return or NUL, a file over 1 MiB or one replaced by a link makes the mutant an ERROR. The file is removed after `down`. Since the binding is read again for each mutant, `up` can also rewrite it for values that aren't credentials.
- The baseline (the unchanged copy) must pass, or no mutant runs (exit 2). The first `up` or `down` that fails or times out (`--up-timeout`, default 45m; `--down-timeout`, default 10m) stops the run, and the rest are `not_run`; a script past its timeout is killed with its whole process group. `--keep-going` goes on after an `up` that exits non-zero, never after a failed `down`, which may have left containers or images behind.
- Each script's output goes to a log file, never to the terminal: `prepare.log`, and `<id>.up.log` and `<id>.down.log` for the baseline (`baseline`) and each mutant, in the instance's folder, `$TMPDIR/proctor-instances/<name>/<number>/`, which the report names as `logs` and keeps until the number is used again; a script that fails names its log in the terminal. As each copy finishes, mutate writes one line on stderr, with its verdict, time and the scenarios that failed, and one every 15 seconds while a copy runs; `--scenario-progress` adds `run`'s line for each scenario, and `--no-progress` writes none.
- The report and the terminal show, for each scenario that failed, its first failing step and check: what was expected and what came back, with secrets and credentials hidden as in a `run` report (see [The mutate report](../reference/reports.md#the-mutate-report)). For a copy whose verdict is `error` after its scenarios ran, they show its first ERROR step, or the first scenario that didn't run, with its reason and message (`first_error`), so you needn't run the mutant again to find it.
- Write some mutants without reading the specifications, or have someone else write them, so the score measures the specifications rather than their fit to known defects. Each full image build takes time, so use `--mutants` to run a few while writing them, `--only` to run them against a few scenarios, as `run --only` picks them, and `--killed-by-only` to run fewer scenarios per mutant.

## How mutate runs the environment's scripts

Mutate runs the scripts `proctor run` runs ([Start the environment from Proctor](environments.md#start-the-environment-from-proctor)), so one `up` builds and starts both the application and each mutant:

- `up` and `down` run from each copy, as if it were the repository: Proctor starts the copy's own copy of each script, the same file as yours since a mutant can't edit a protected input, with the copy's folder as its working folder. An `up` that builds from the folder it runs in, or from a path relative to its own (`"$(dirname "$0")/../.."`), builds the mutant without a change. They get `run`'s variables for one instance, `PROCTOR_ENV_FILE`, and `PROCTOR_MUTANT` (`baseline` or the mutant's id) and `PROCTOR_MUTANT_DIR` (the copy's folder); they get no argument, as under `run`.
- The binding is read from `environment.binding` after each copy's `up`, so `up` can write another for each copy.
- An `up` that only writes the binding for an application already running, as the one `proctor init` writes, runs every copy against that unchanged application, so every mutant survives: mutate needs an `up` that builds and starts the copy it runs in.
- `prepare` runs once, before the baseline, from your repository, under the same lock as `run`'s and within `--up-timeout`, with `PROCTOR_INSTANCES` (1), `PROCTOR_SHARED_DIR` and `PROCTOR_CHECKOUT` ([What the scripts get](environments.md#what-the-scripts-get)), so it can fill caches or pull images; its log is `prepare.log`. What it builds comes from the unchanged repository and is shared with other runs, so it never holds a mutant: build the application in `up`. A `prepare` that builds the application makes every mutant survive, since every copy then runs the unchanged build. Should `prepare` fail, no copy starts (exit 2).
- The copy has no `.git` and no ignored files, so an `up` that runs `git` or reads an ignored file, such as a local `.env`, fails on the baseline.
- As under `run`, Proctor marks the instance's number before each copy's `up` and clears the mark after a `down` that succeeds, so a run that takes the number after a mutate that was killed runs `down` first.

## Run each mutant against its killed_by

`proctor mutate --killed-by-only` runs each mutant that has `killed_by` against only those scenarios, and the mutants without `killed_by` against every selected scenario, as without the flag. A mutant with a short `killed_by` then costs its build and a few scenarios instead of the whole suite.

The baseline runs the scenarios the mutants will: when every selected mutant has `killed_by`, only the scenarios their `killed_by` lists name, in file order, so a scenario outside them, such as one that fails on a known bug, doesn't stop the run; when one has none, every selected scenario. The `Baseline:` line says which, and the report lists them as `selected.baseline_scenarios`. A mutant is still killed only by a scenario that passed on the baseline.

The verdicts mean the same: a mutant is killed only when a scenario its `killed_by` names fails, and otherwise survives, which counts as it does without the flag. What the faster run gives up:

- It never reports `killed_elsewhere`: a mutant only another scenario catches is `survived`, so a `killed_by` that names the wrong scenarios isn't pointed out. Run without the flag now and then to find those.
- It can't show that a scenario outside `killed_by` also catches the mutant.
- Each named scenario runs without the scenarios before it in the file, as `run --only` runs it. The baseline runs the scenarios of all the lists together, in order, so a scenario that passes only after others have run, which [environment invariants](specifications.md#environment-invariants) help find, can fail alone on a mutant and count as a kill.

`proctor diff` lists a removed mutant (`mutant_removed`), a changed edit or `killed_by` (`mutant_changed`) and a changed `mutation.mutants` or a removed `mutation` key (`mutation_changed`, `mutation_removed`) as weakenings, and a mutants file that one side can't decode as a list of mutants as `not_analysed`; an added mutant isn't a weakening. It also lists, as information and never as a weakening, each scenario or table case the change adds that no mutant names in `killed_by` (`scenario_kills_no_mutant`, [Information](../reference/diff.md#information)): a new scenario is shown to catch something only by a mutant it kills, so add one, with `killed_by` naming the scenario.

## The HTML report

`proctor mutants html` draws a report `proctor mutate --report` wrote as pages to open in a browser, so a long run can be looked at again without running it again:

```sh
proctor mutate --report /tmp/mutate.json
proctor mutants html /tmp/mutate.json --out /tmp/mutate-html --coverage /tmp/cover.txt
open /tmp/mutate-html/index.html
```

- `index.html` has the counts per verdict, the mutation score, the run time, Proctor's version, the survivors (`survived` and `killed_elsewhere`) with links to them, and a table of the mutated files, those with survivors first. The score is the mutants a scenario caught (`killed` and `killed_elsewhere`) out of those and the `survived` ones; `error` and `not_run` mutants aren't in it.
- Each mutated file gets a page with its whole source and line numbers. A mutated line carries each mutant's verdict as a word, not only a colour, and under it the mutant's id, title, operator (for a generated mutant), verdict and message, the scenarios that failed ("no scenario failed" otherwise) with the first failing check of each, and its `killed_by`, and a diff of the lines its edit changes. A mutant whose edit didn't apply in the run is listed at the top of its file's page. With `--coverage` (a text profile, mapped to files as for `mutants generate`), lines in blocks that never ran are greyed and marked "never ran".
- The pages are read from the repository the report names, as it is now. A mutant whose edit applied in the run but whose `find` is no longer in its file, or no longer at its `line`, refuses the pages (exit 2), naming the mutant, rather than drawing the wrong lines; a file that changed elsewhere gets a warning and a note on its page.
- Each page is plain HTML that stands alone, with the stylesheet inline in one `<style>` element: no script, no other file, nothing loaded from the network, so it renders the same opened from disk. Its Content-Security-Policy is `default-src 'none'; style-src 'sha256-…'; img-src 'none'`, the hash computed from the same embedded stylesheet bytes the page holds, so only that `<style>` element applies and no `style=` attribute is used. All text, source code, titles, scenario ids and file names included, is escaped by `html/template`, and file pages are named `file-0001.html` and so on, never after their paths.
- `--out` must be outside the repository (exit 3: the pages hold its source code), not a symbolic link, and new or empty unless `--force`, which replaces the pages' files in it and leaves its other files. Each file is written with mode 0600 and the folder, when Proctor creates it, with 0700.
- The report must have `provenance.repository` and `edits` for each mutant (feature `mutants.html`); one without them is refused (exit 3).

## Drafting mutants with an agent

`proctor mutants generate` below reads Go only and makes small syntactic changes. For an application in another language, or for defects a person would actually ship, such as a missing permission check, a write that never happens or the wrong field returned, a coding agent can draft mutants for you. The draft is a suggestion: a person reviews it, and Proctor checks every edit before anything counts.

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
3. Run them with `proctor mutate --mutants <id>,<id>`, or all of them, and read each survivor: either a scenario is missing, or the mutant doesn't change behavior and should go.

The mutants file is under `proctor/`, so adding the draft needs a code owner's approval like any other protected change.

## Generating mutants

`proctor mutants generate` writes a first draft of mutants for a Go project, so nobody types hundreds of edits by hand. It reads Go only, with the standard library's parser, and applies eight operators:

| Operator | Change |
|---|---|
| `negate` | an `if` or `for` condition `c` becomes `!(c)` |
| `boundary` | `<` and `<=`, `>` and `>=` swap |
| `equality` | `==` and `!=` swap |
| `logic` | `&&` and `\|\|` swap, with parentheses added where the swap would change how the expression groups |
| `swallow` | in a function whose result is `error`, a returned error becomes `nil` |
| `remove-call` | a call statement or a `defer` is removed (`_ = 0` after a label) |
| `bool` | `true` and `false` swap |
| `constant` | an integer literal n becomes n+1, never in an array length or a shift, never to a type's largest value, and never to a value a neighbouring `case`, map key or constant already has |

```sh
proctor mutants generate --out /tmp/gen.yaml --index /tmp/gen.md \
  --coverage /tmp/cover.txt --build-check --limit 300 --seed 1
```

- Every mutant has one edit with `line` and `find`, the exact source text of the changed expression or statement, so `proctor mutate` changes exactly that spot and a stale line is an ERROR. When that text also starts elsewhere on the same line, `find` runs on to the end of the line, or starts at the line's first token, until one match starts there; a mutant whose `find` can't be made unique, is over 512 bytes, or leaves a file that doesn't parse is left out.
- `--coverage` takes a text profile (`go tool covdata textfmt -i DIR -o FILE`, or `-coverprofile`). With it, a mutant is written only where a block that ran (count above 0) holds the changed code; package-level values count as run when any block of their package ran. Profile paths are import paths, mapped to files through each `go.mod`'s module path. Without it every line is used, with a warning. To get a profile from your scenarios, build the application with `go build -cover`, run it with `GOCOVERDIR` set, run the scenarios, and stop it with a normal exit (counters are written at `os.Exit` or when `main` returns, not on a kill).
- `--build-check` keeps a mutant only if `go build -trimpath -o /dev/null ./...` and `go vet` of its package, run in the module that holds the file, still pass on a copy of the listed files with the mutant applied, with `GOOS`/`GOARCH` from `--goos`/`--goarch` (default `linux`/`arm64`) and `CGO_ENABLED=0`. `--jobs` (default 4) copies run at once, each reused and restored after each mutant; mutants that fail are replaced by the next ones until `--limit` is reached. The unchanged copy must build, or the command exits 2. Without the flag nothing is built, with a warning; even then, a removal that would leave a local variable or an import unused, and the removal of a `panic` in a function with results (which may then lack its final return), isn't generated.
- Choosing is spread first: the first pass takes one mutant per function and operator (closures count as their own function, `main.func1`), then later passes fill up to `--limit` (default 300), round-robin over the functions. Order within a pass comes from `--seed` (default 1): the same files and flags give a byte-identical file.
- Scope: the files `git ls-files -co --exclude-standard` lists, built for `--goos`/`--goarch`, minus `*_test.go`, generated files (`// Code generated … DO NOT EDIT.`), `vendor/`, `testdata/`, folders starting with `.` or `_`, and the protected inputs. `--include` and `--exclude` take path globs (`**` matches any folders; `dev/` means `dev/**`).
- Output: `--out` (required) gets a YAML list that passes `proctor validate` when added to the mutants file, with titles such as `boundary in parseLimit (limits.go:16)`. `--index` adds a `.csv`, `.md` or `.markdown` table of id, file:line, operator, function and coverage (`yes`, or `unknown` without a profile), and `--out-json` the same mutants as JSON. Each is written with mode 0600; the configured mutants file is always refused, and a path inside the protected inputs needs `--force`. A mutant whose file, line, find and replace already appear in the configured mutants file isn't generated again, and no two generated mutants share a file, find and replace.
