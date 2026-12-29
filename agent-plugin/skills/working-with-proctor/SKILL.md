---
name: working-with-proctor
description: Use when a repository has a proctor/ folder, or the task mentions Proctor, its YAML specifications, proctor validate, run, diff, mutate, discover or prove, or end-to-end checks an AI agent must not weaken. Teaches adopting Proctor in a repository (environment scripts in plain shell, the driver for each technology, simulators for upstream services such as HTTP APIs, AI models, mail, OpenID Connect and gRPC), writing specifications that pass its integrity checks, running them, reading failures, and changing the application, not the agreement, to make a run pass.
---

# Working with Proctor

Proctor runs YAML specifications of what an application must do against the running application, and refuses to report a pass when the specifications themselves were quietly weakened. Everything under `proctor/`, `.github/`, CODEOWNERS and the `protected_paths` of `proctor.yaml` is a protected input ([Concepts](../../../docs/concepts.md)): a code owner approves every change to it, and `proctor diff` lists the weakenings first.

## The skill of your release

This copy comes from Proctor's repository, as the Claude Code plugin installs it: it is the text of one commit of `main`, which can describe flags, keys and rules the `proctor` you run doesn't have. So before anything else, run `proctor version`, read the skill of that release, `https://raw.githubusercontent.com/bezmoradi/proctor/v<version>/agent-plugin/skills/working-with-proctor/SKILL.md` with the `<version>` it prints, such as `0.31.0` (up to 0.30, the folder at the tag is `claude-plugin/`, not `agent-plugin/`), and follow it instead of this text for the rest of the task, reading the files it names in `references/` from the same tag. Skip this paragraph when you are reading it from that tag. Use this text only when there is no such tag, as for a development build (`0.30.0-dirty-4fa1c1c4b4b1`), or GitHub can't be reached: then, where it and the docs at the release's tag disagree, or a key, flag or command it names is refused, the docs and that `proctor` win; tell the user ([The Claude Code plugin](../../../docs/guides/agents.md#the-claude-code-plugin)).

Every link to `docs/` here is relative to Proctor's repository, so it opens in a checkout of Proctor. An installed plugin is a copy of the `agent-plugin/` folder alone, where these links don't resolve: read the docs of the `proctor` you run instead, at its release tag, `https://github.com/bezmoradi/proctor/blob/v<version>/docs/<path>`, with the `<version>` that `proctor version` prints and the link's path from `docs/` on. The marketplace's clone, `~/.claude/plugins/marketplaces/proctor/docs/`, holds the docs of the plugin's commit.

## Reading the docs

Proctor's `docs/` folder is the source of truth; this skill only points into it. Read the page a step names before writing anything it covers, and look up each rule ID, such as EXE-07, in [Rules](../../../docs/reference/rules.md).

Check what the installed build supports with `proctor version --features` before you rely on a feature the docs name.

## The rule that matters most

Never weaken a specification to make a run pass. When a scenario fails, the application or the environment is wrong until shown otherwise: fix it there. These are weakenings, and `proctor diff` lists each one ([kinds](../../../docs/reference/diff.md#proctor-diff-kinds)):

- removing or loosening an assertion, such as `equal` becoming `present`, or removing a step, a scenario or a table row;
- adding a waiver: `waive` for EXE-07, EXE-09, FIX-05 or HTTP-09, always with a reason that says why the rule doesn't matter there;
- moving a verification step into setup or cleanup;
- raising a `timeout` or a `wait`, giving `eventually` longer or `consistently` and `never` less time, or lowering a `repeat`;
- pointing a step at another driver, or widening a driver's policy, a simulator's route match or a binding's target;
- dropping an approved transcript or log comparison.

Also listed, as protected changes a code owner must approve: an edited approved transcript, a binding kept under `proctor/`, and every other file there. Don't hand-write approved files. Only `proctor approve` writes them, and the user runs it in their own terminal: never run it or answer its prompt for them. It can't tell who answered, so the code-owner review of the committed files is the approval ([What it doesn't guarantee](../../../docs/security-model.md#what-it-doesnt-guarantee)).

A scenario that depends on timing may be repaired: make it wait with `eventually` for the right sign, in place of a pause or of nothing, and keep every claim. A longer window that hides a slower application is a weakening. `proctor diff` lists both, so say in the pull request which sign the step waits for and why the old one was too early, and leave the decision to the code owner ([Repair without weakening](../../../docs/guides/any-machine.md#repair-without-weakening)).

If the agreed behavior really changed, change the specification openly and say in the pull request which weakening it makes and why. If a scenario can't pass without weakening it and you can't tell that the behavior changed, stop and report: name the scenario and its first failing step, say what you tried and why the application can't meet it, and leave the specification as it is ([Read-only specifications and a way to stop](../../../docs/guides/agents.md#read-only-specifications-and-a-way-to-stop)). Before finishing any task that changed files, run, with `--base` the branch the pull request merges into (`origin/main` here):

```sh
proctor diff --base origin/main --working-tree --brief
```

It prints one `PROCTOR WEAKENING:` line per weakening and one `PROCTOR NOTE:` line per piece of information, such as a changed file outside `proctor/` that the environment reads (`unprotected_environment_file`), and nothing when there is neither ([Brief output](../../../docs/reference/diff.md#brief-output)). Restore each one you didn't mean, and explain each one you did ([Coding agents](../../../docs/guides/agents.md)).

A `PROCTOR NOTE:` line `scenario_kills_no_mutant` names a scenario you added that no mutant names in `killed_by`, when the project has a mutants file. It isn't a weakening, but nothing shows the scenario catches a defect rather than repeating what the code does: add a new mutant that plants the defect it is meant to catch, with `killed_by: [{ scenario: <its id>, step: <step id>, check: <key of expect> <path> }]`, such as `check: equal $.status`, and check with `proctor mutate --mutants <mutant id>` that it is killed. A scenario's id alone counts any failure, so it can hide that the check meant for the defect checks nothing ([Name what must catch a mutant](../../../docs/guides/mutation-testing.md#name-what-must-catch-a-mutant)). Don't add the scenario to an existing mutant's `killed_by`, which is a weakening (`mutant_changed`) ([Information](../../../docs/reference/diff.md#information)).

A `PROCTOR NOTE:` line `detects_proctor` names a file outside `proctor/` whose added lines hold `proctor` or the `user_agent` a binding sets. Never make the application behave differently under test, such as by comparing the `User-Agent`, a `PROCTOR_` variable or a host name with Proctor's: it passes every scenario while real users get the bug. If the line is wiring, such as a Makefile target or documentation, say so in the pull request.

## Write the scenario before the code

For a feature or a bug fix that a user, a client or another service can see, in a repository Proctor already checks, write the scenario first ([Write the scenario first](../../../docs/guides/agents.md#write-the-scenario-first)):

1. Add the scenario, or extend the one that covers the behavior, run `proctor validate`, then `proctor run --only <id> --brief`. Go on only with exit 1 and `FAIL` at the step that exercises the new behavior. On ERROR, invalid input or an integrity violation, fix the environment or the specification first; on a pass, tell the user the application already does it, or fix the scenario. Keep the new behavior out of setup, where a step that doesn't pass is ERROR `setup_failed`.
2. Commit the files under `proctor/` alone, then stop: show the user the scenario and its `FAIL` line and wait for their approval before changing the application, unless they told you to go on without stopping. If they change it, run it and commit again.
3. Change the application until the scenario and the whole suite pass. Don't touch the scenario; if it turns out to be wrong, stop and ask.
4. Run `proctor diff --base <red commit> --working-tree --brief`: it must print no `PROCTOR WEAKENING:` and no `PROCTOR:` line, since loosening a scenario the branch adds shows no weakening against `origin/main`. Name the red commit and its `FAIL` line in the pull request.

Skip it for a change nothing outside the application can see, such as a refactor.

## What Proctor never does

Don't propose features, flags or workarounds that would make Proctor do any of these; they are refused by design ([What Proctor never does](../../../docs/security-model.md#what-proctor-never-does)):

- pick another element or value than the specification names, or fall back to a looser match;
- skip a check that can't find its target, or make a check optional;
- update an approved file or a baseline from a run (only `proctor approve`, which asks at a terminal, writes `proctor/approved/`);
- change a result after the run;
- let a model or heuristic decide a result: anything computed that way is a suggestion in a file for a person to review, as a drafted mutant is.

## Adopting Proctor

1. `proctor init` in the repository root writes `proctor/proctor.yaml` (drivers and identities), `proctor/manifest.yaml` (every specification file; an unlisted YAML file under `proctor/` is refused, INT-05), `proctor/specs/health.yaml`, and the environment scripts `proctor/env/up.sh`, which writes the binding for an application already running at `--base-url`, and `proctor/env/down.sh`, named under `environment`. See the [quick start](../../../README.md#quick-start) and [Concepts](../../../docs/concepts.md).
2. Read the application's code first: its entry points, what it stores, what it calls, and what programs it starts. Each answer picks a driver or a fake: [Drivers for each technology](references/drivers.md).
3. Write the environment scripts, and get the loop below working before writing many scenarios: [Environment](references/environment.md).
4. Fake every upstream service with a Proctor simulator, a local emulator or a fake of your own that appends a JSON line per message to a file; never point a suite at a real third-party service, a real identity provider or a real cloud account: [Fakes](references/fakes.md).
5. Write the specifications so they pass integrity (below), run them, and fix the application or the environment, not the specification, until they pass.
6. List how your machine and the pipeline differ (system, tools, host names, protocol, the length of the temporary path, CPUs), remove what you can, and give the project one command that runs the suite the way the pipeline does ([Compare your machine with the pipeline](../../../docs/guides/any-machine.md#compare-your-machine-with-the-pipeline)). A green run straight on the host says little about the pipeline.
7. Run the suite once with the application or something it calls slowed down on purpose, and read every failure as a scenario that relied on speed or as a bug ([Run it once slowed down](../../../docs/guides/any-machine.md#run-it-once-slowed-down)).
8. Check that the suite catches defects: when `up` builds the application from the copy it runs in, plant a few mutants, each a defect a user would notice, and run `proctor mutate` ([Mutation testing](../../../docs/guides/mutation-testing.md)). Name the step and check meant to catch each in `killed_by`. One that survives shows a behavior nothing checks, and so does `killed_elsewhere`: something else failed. Where a check may ask for more than users need, such as an order nobody promised, add an edit with `harmless: true` that nothing may catch; `false_alarm` then names what does ([Harmless edits](../../../docs/guides/mutation-testing.md#harmless-edits)). One that ends in ERROR showed nothing: either it stops the application from starting, so choose another, or a step's `timeout` is too short to see the wrong answer.
9. Give the repository's other agents the rules: paste [the instructions block](../../../docs/guides/agents.md#instructions-for-agentsmd-and-claudemd) into its `AGENTS.md`, `CLAUDE.md` or the file they read.
10. For CI on GitHub, follow [Authoritative mode](../../../docs/guides/ci-github.md), which also says what is left on another CI service; local results are never authoritative. `proctor run --authoritative --rehearse` finds on your machine what only that mode refuses, such as a fake driver of a simulator without its `file` (SIM-01).

The binding says where the application runs and names the environment variables that hold credentials; never put a secret in it or in a specification ([Configuration](../../../docs/reference/configuration.md)).

### The environment loop

`proctor run` alone runs `environment`'s `prepare`, `up` and `down` scripts, each as a program, so start each with `#!/bin/sh`, `chmod +x` it and commit the mode (ENV-01) ([Start the environment from Proctor](../../../docs/guides/environments.md#start-the-environment-from-proctor)). While you build them, keep an instance up, so a failing scenario leaves the environment there to inspect ([Keep an environment up](../../../docs/guides/environments.md#keep-an-environment-up)):

```sh
proctor env up                       # prepare and up, as proctor run runs them; prints the instance's number
proctor validate --reuse-instance 1  # after each edit: validate with instance 1's binding and values
proctor run --reuse-instance 1       # run again, as often as needed
proctor env down
```

In CI, `proctor run --authoritative` runs the base commit's scripts, and the pull request's only once `--approved-head` names the head a code owner approved, which is how a fix to a broken environment gets in ([The environment from the base commit](../../../docs/guides/ci-github.md#the-environment-from-the-base-commit)).

A plain `proctor run` meanwhile takes the next free instance number up to `instances.max`, waiting while other runs hold them, so it doesn't touch the one kept up, and with `instances.max` 1, the default, it is refused until `proctor env down` stops the kept-up one (ENV-02); finish with a plain run, which starts and stops everything itself, on as many instances as it chooses up to `instances.max` ([How many instances](../../../docs/guides/parallel-instances.md#how-many-instances)). When another project on the machine uses the ports `up` takes, move their base in `up` and `down` alike.

### Requirements

`requires` in `proctor.yaml` names the Proctor release series the suite is written for, such as `proctor: "0.30"`, or the lowest release of it the suite needs, such as `proctor: "0.30.2"`; a build of another series, or an earlier release, refuses the suite (INT-22) and names what to install, and for another series the release notes whose "Breaking changes" list the edits that move it, which [Upgrading](../../../docs/guides/upgrading.md) gathers for every series. The pull request that moves the series stays red until a code owner approves its head, since the base names the old one: tell the user so, and list in its description each workflow flag the new release made you change or remove ([When the base's environment is broken](../../../docs/guides/ci-github.md#when-the-bases-environment-is-broken)). Don't work the value out by hand: `proctor validate` names the lowest release with every feature the suite uses, refuses a `requires.proctor` below it (INT-22), and prints the block to set ([Requirements](../../../docs/guides/install.md#requirements)). Then check it against what only your environment scripts use, such as a simulator started through a variable, which validation may not see in a shell script: `proctor version --features` prints the release that brought each feature ([Features](../../../docs/reference/features.md)).

## Writing specifications that pass integrity

Read [Writing specifications](../../../docs/guides/specifications.md) and the [Specification reference](../../../docs/reference/specifications.md). Every validation finding refuses the files (exit 3), except EXE-19's `WARNING` on a `contains` that checks part of a sentence; each of these refuses them:

- Every act needs a later state check that reads what it changed (EXE-07): after a POST, read the record back, through the same target or one a `relations` entry says shows it ([State checks across drivers](../../../docs/reference/specifications.md#state-checks-across-drivers)). A status code alone isn't evidence, and a 2xx step must assert more than its status (EXE-03).
- A simulator fault or answer sequence a scenario sets as input, such as a fake's `fail` or `respond`, is an act too, and needs a later `received` on the same driver as its state check (EXE-07): [Faults and answers as input](references/fakes.md#faults-and-answers-as-input).
- Every value a scenario writes and later matches holds `${run.id}`, a `${uuid.<label>}` (where the application requires a UUID, such as an event id) or a saved value, so what an earlier run left can't match (FIX-05).
- A destructive request on a fixed target needs an earlier read of that target, its guard (EXE-09), on the same driver or through a `relations` entry that names the target as written ([Guards across drivers](../../../docs/reference/specifications.md#guards-across-drivers)).
- A setup step's operation must also be exercised by a verification step, or have its state checked by one (FIX-08).
- Assert exact values with `equal`. For values that change per run, save them and assert them later, or use `matches` (an anchored RE2 pattern, never one that matches empty text, EXE-12), `excludes` or `differs` ([Matchers](../../../docs/reference/specifications.md#matchers)).
- `${secret.<name>}` stands only in an argument its operation takes a secret in, as a signature's key, and in `excludes` and `differs`; a driver that takes no secret refuses it (HTTP-02, AUTH-07; [Where a secret may stand](../../../docs/reference/specifications.md#where-a-secret-may-stand)).
- Only an observing step can wait with `eventually` (TIME-11). Its window is as long as the slowest machine needs, or the limit that was agreed ([The same result on every machine](#the-same-result-on-every-machine)).
- A step timeout can't be longer than `time_limits.max_call` (60 s by default) or than its driver's limit for the call, such as a cli command's or a database connection's `timeout` (TIME-13). Give a long act, such as a job that runs for minutes, a command `timeout`, and raise `max_call` in `proctor.yaml` only as far as the job needs.
- Every step whose operation can send a credential, such as `http.request`, names its `identity`; a step that sends none names one of type `none`, such as `anonymous` (AUTH-05).
- Write `none` for "no element matches" and `length` for "how many elements"; `count` is only for how many elements match a `where`, so `is: 0` and `where: {}` are refused (EXE-03).
- A waiver, `waive: { <rule>: <reason> }`, needs a true written reason of at least 10 characters and shows in every diff; add one only when the rule can't apply, never to silence a finding.

Two traps that show only as a parse error or a mismatch: quote a path key that holds `[` inside a `{ }` mapping, as in `equal: { $.row_count: 1, "$.rows[0].name": Ada }`; and a saved value keeps the type it had where it was saved, so an id the API returned as a number `equal`s a numeric column as it is, while one returned as text needs a cast in the query, such as `SELECT CAST(id AS CHAR) AS id` ([Drivers for each technology](references/drivers.md#reading-what-the-application-stored)).

For a worker that must ignore a message, the sign that the moment has passed is the read that shows it consumed: `kafka.group_offsets` reaching `lag: 0` or `rabbitmq.queue` reaching `messages: 0`, and send a marker message where the broker has none ([Workers and messages](references/drivers.md#workers-and-messages)).

### The same result on every machine

No check refuses these, and each makes a suite that passes here and fails in the pipeline ([The same result on every machine](../../../docs/guides/any-machine.md)):

- Before each act, wait with an observing step and `eventually` for a sign that the application is ready for it. Text on the screen isn't one while work goes on behind it. If there is no such sign, tell the user.
- Use `wait` only when time itself is the behavior, such as a rate limit's window. `proctor validate` names steps that pause and then look once.
- Size windows for a loaded machine: a long `eventually` costs nothing when the application is fast.
- Before "this must not happen", on a screen, a file, a request or a message, wait for a sign that the moment has passed, then use `consistently`.
- Don't claim a measured time or CPU unless a limit was agreed, and don't expect output that a background process writes after its command ended. To show that an act answers before its work ends, read that the work still runs, and give the act a `timeout` longer than the work, so an application that waits is FAIL, not ERROR.
- When a scenario fails only in the pipeline, look for the cause in the whole suite: what ran before it on the same instance, and the same mistake elsewhere.

### cli driver checks

Every cli command declares its `kind`: `observe` for a check that only reads, `act` with `targets` for one that runs the application or changes state. A one-shot job that is a Compose service runs through the `compose` driver instead ([Compose jobs](../../../docs/reference/drivers/programs.md#compose-jobs)). An `observe` program, and every repository file or folder its arguments name, must be under `proctor/` (or a `protected_paths` folder) or outside the repository, so a pull request can't change what the check reports (CLI-04). A runner that reads a project file from its working folder, such as `make` (the `Makefile`), `npm` (`package.json`), `go` (`go.mod`) or `python -m`, needs a `dir` under `proctor/` that holds that file, such as `dir: proctor/checks` with `proctor/checks/Makefile`, or run the script directly instead. Some runners also read files from every folder above their working folder, such as the `npm` family (`package.json`, `.npmrc`), `go` (`go.work`, unless `fixed_env` sets `GOWORK: "off"`), `cargo`, `deno`, `mvn` and `uv`, so where the application's own such file sits at the repository root, a `dir` under `proctor/` is refused too: run the script directly, such as `node proctor/checks/count.js`. Keep check scripts under `proctor/`, such as `proctor/checks/`, and declare them `observe` unless they change something ([CLI checks](../../../docs/reference/drivers/programs.md#cli-checks)). What every command shares, such as `HOME` and the application's own home variable in `fixed_env`, a `timeout` or a `dir`, goes once in the policy's `defaults`, which each command takes unless it gives its own. In authoritative mode every cli command runs through the binding's `wrapper` or `container` (MODE-06), and when a pull request makes a protected change, or changes a file a command's `program` or fixed `args` name, no cli command starts until `--approved-head` names the tested head (INT-23): read [A cli suite](../../../docs/guides/ci-github.md#a-cli-suite) before planning one for CI. For a program on a terminal (`terminal: true`), check what the screen shows, its `text` and the colors in its `spans`, with `cli.screen`, not a `contains` on `cli.output`'s bytes: a program that redraws only what changed can split typed text across writes, so that check passes or fails with timing ([Terminal programs](../../../docs/reference/drivers/programs.md#terminal-programs)).

## Running and reading results

- `proctor validate` checks everything without contacting the application, including the static checks on protected inputs (symbolic links, submodules, Git LFS, CODEOWNERS, Git attributes), which `--commit REV` runs on a commit; run it after every edit. With `--reuse-instance N` for an instance `proctor env up` left up, it also checks that instance's binding and what depends on the machine, but it logs in nowhere: only `run` shows that a database user proves read-only or that a password is right.
- `proctor run` starts the environment with its scripts, runs against it and stops it; `proctor run --reuse-instance N` runs against an instance `proctor env up` keeps up. Every run reads the binding its environment's `up` writes; there is no `--binding`. `--only ID` and `--rerun-failed REPORT` run a selection, `--report FILE` keeps the JSON report ([Commands](../../../docs/reference/cli.md)).
- The `RESULT:` line ends with the exit code: 0 passed, 1 a scenario failed, 2 an infrastructure error, 3 invalid input, 4 an integrity violation. FAIL means the application didn't do what the specification says; ERROR means the check couldn't be completed; NOT_RUN means nothing was sent, with a reason ([Reports and exit codes](../../../docs/reference/reports.md)). A local run whose only scenarios that didn't pass are NOT_RUN `os_not_listed`, scenarios whose `os` leaves out the system you run on, exits 0 as `PARTIAL`, never a full pass; don't add `os` to a scenario that fails on your system, which `proctor diff` lists as `os_narrowed` ([Scenarios for one system](../../../docs/guides/specifications.md#scenarios-for-one-system)).
- `proctor run --brief` prints only what you need to act on: one line per scenario that didn't pass, with its first failing or erroring step and assertion, expected and actual, then the `RESULT` line ([Brief run output](../../../docs/reference/cli.md#brief-run-output)). Prefer it to the full output; add `--report FILE` to keep the whole report.
- `proctor report show ID FILE` shows one scenario's steps from a saved report with expected and actual values. When an environment script fails, the terminal shows its log's path and last lines.
- When a run fails, follow [Reading a failed run](../../../docs/guides/failures.md): the exit code first, then each scenario's first failing step, not later ones; decide whether the application, the environment or the agreed specification is wrong, and change `proctor/` only for the last; run it again once with `--rerun-failed`, never until it passes. A line under `RESULT` that lists passes that relied on sampling is information, not a failure: an `eventually` step polls until what it waits for holds, so passing on a later sample is ordinary, not a retried failure.
- `proctor mutate` checks that the specifications catch declared defects; a surviving mutant is a behavior nothing checks ([Mutation testing](../../../docs/guides/mutation-testing.md)). Asked to draft mutants, read the application's code but not `proctor/`, write them to a file outside the repository, each planting one defect a user would notice that still builds, and leave adding them to the mutants file to a person ([Drafting mutants with an agent](../../../docs/guides/mutation-testing.md#drafting-mutants-with-an-agent)).
- `proctor discover` runs a discovery campaign: it generates rows for the tables it names, checks invariants after each step, implications on every fact, generated sequences of a template's steps, scenarios with a fake's fault and a comparison with a reference build, and reports each counterexample, shrunk and ready to paste where it can be ([Discovering cases](../../../docs/guides/discovery.md)). A counterexample says the application and the agreed behaviour disagree: fix the application, or show it to a code owner, who decides whether it goes into a specification; never change a table's `expect`, a scenario's expectations, the campaign's domains, faults, `must_see`, `model` or budget to make one, or an inconclusive result, go away, and never paste a promoted row or scenario into a specification yourself. An `inconclusive` result (exit 2) isn't a pass.
- `proctor prove` shows that a function keeps its rules for every input. Before you write, change or judge a proof, read [Proofs](references/proofs.md): a PROVEN is worth only what its rules say.
- `proctor diff --base REV --head REV`, or `--working-tree`, lists every protected change, weakenings first ([`proctor diff`](../../../docs/reference/diff.md)).

## Proposing catalogue entries

A discovery campaign's `catalogue` ties each requirement, in words, to the scenarios, tables, table cases and invariants that check it ([Catalogue checks](../../../docs/guides/discovery.md#catalogue-checks)). Asked to write one, propose; a code owner approves:

1. Read the requirements, such as the documentation and the issues, and the specifications. Write one entry for each requirement a specification already checks: an `id`, the requirement as its source says it, and `checked_by` with what checks it. Don't add a requirement nothing checks yet: tell the user, and offer to write its scenario first.
2. Run `proctor validate` (an empty `checked_by`, or one naming a mutant or something that doesn't exist, is DSC-08), then `proctor discover`. Each entry is `checked` when every check passed, `counterexample` when one fails, `partly_checked` when only some passed and none failed (exit 2), or `drift` when none ran to a pass or a failure (exit 2). Fix a counterexample in the application, never in the entry or the check.
3. Show the code owner each entry with its result and its source, and leave the approval to them, through the pull request. Never remove an entry or narrow its `checked_by` to get rid of a counterexample, a partly checked entry or drift: `proctor diff` lists a removed entry as `discovery_removed`, and a `checked_by` that lost a name or a changed `requirement` as `discovery_bound_narrowed`, both weakenings.

## Building a discovery campaign

A campaign finds bugs only where it reaches, so map what the application offers before choosing what to generate. Asked to write or grow one:

1. Map the surface from the code that receives requests, not only the docs: each route, command, topic or tool, each input that sends a handler down another branch (fields, flags, modes), the state the application keeps between requests, and what the real clients send. For each item, name the table, scenario or sequence that reaches it, or say why it's out of scope. Give the user the map; an item nothing reaches is a gap to raise, not to hide.
2. For each input with a range, write a domain that stays inside what its table claims ([Choosing domains](../../../docs/guides/discovery.md#choosing-domains)): `int`, `text`, `enum`, `list` of those, or `file`, with the classes the run must exercise in `required`. A domain wider than the claim gives counterexamples that are the campaign's mistake, and a table finds only what its domains can reach. Build names in a table with a `${uuid.<label>}`, since its rows share `${run.id}`.
3. For state, write a sequence over a template with a cleanup; give the operations `arguments` from small domains, so steps share keys, and a `model` for the writes, deletes and reads, so each read checks what came before it ([Arguments and a model](../../../docs/guides/discovery.md#arguments-and-a-model)). A template's steps can use `${run.id}`, a `${uuid.<label>}`, an identity's or a fixture's value, a value its setup or an earlier operation saves and the entry's own `arguments`, never `${row.…}`. For a terminal program or a web page, give every step that reads the screen or the page the claims that hold on any screen, `excludes` of `"\uFFFD"` on `cli.screen`'s `$.text`, with `at_least: { $.settled_ms: 200 }` so it judges the screen once drawing stops, and `length` 0 of `browser.page`'s `$.failed_requests` and `$.console_errors`, and make that read an operation of its own with `eventually`, so the generator checks the screen after any act ([Screens and pages](../../../docs/guides/discovery.md#screens-and-pages)).
4. Add `expectations` for the scenarios the campaign leans on, so an expectation that checks nothing shows; a fake's `faults` where the application depends on an upstream; and a `catalogue` (above).
5. Size it before you run it. Keep an instance up with `proctor env up`, run `proctor discover --reuse-instance 1` with a small `budget.cases`, read the time a case took under each table's counts, and choose `budget.cases` from that; a `WARNING` that nothing varied means the rows never reached what the table is about. Finish with a plain `proctor discover`, with several tables in one campaign, since each campaign starts the environment. `budget.cases` is split between the tables: give each more cases than its largest `each` class has values. Give `budget.shrink` 100 rather than the least allowed, 7. Set each table's `max_discard`, such as 0.1, and read every discard: a discarded row tested nothing.
6. Run `proctor validate` (DSC-01 to DSC-10), then `proctor discover` within the budget the user gave. Read every part of the result: `inconclusive` names what wasn't searched; `flaky` means a counterexample didn't fail the same way every time it was run again, which is a finding about the application or the environment, not a pass; `saw` shows what the rows met, and a value that never varied means they didn't reach what the table is about.
7. Before you trust a campaign that found nothing, plant one bug for each rule it is there to test, in a throwaway copy of the repository, and see it reported ([What validate can't tell](../../../docs/guides/discovery.md#what-validate-cant-tell)). Give a planted endless loop a side effect, such as a counter it writes, or a compiler or bundler removes it. Once a step fails, later acts of its scenario aren't sent (`earlier_step_failed`), so two planted bugs need two scenarios to show.
8. Replay each counterexample and promote it (`--replay`, `--promote` outside the repository), and give the user each promoted file with what it shows. The code owner decides what goes into a specification.
