---
name: working-with-proctor
description: Use when a repository has a proctor/ folder or the task mentions Proctor, its specifications, proctor validate, run, diff or mutate, or end-to-end checks an AI agent must not weaken. Teaches adopting Proctor, writing YAML specifications that pass its integrity checks, running them, reading failures, and changing the application, not the agreement, to make a run pass.
---

# Working with Proctor

Proctor runs YAML specifications of what an application must do against the running application, and refuses to report a pass when the specifications themselves were quietly weakened. Everything under `proctor/` is a protected input: a code owner approves every change to it, and `proctor diff` lists the weakenings first.

Proctor's documentation is the source of truth; this skill only points into it. Read the page a step names before writing anything it covers: <https://github.com/bezmoradi/proctor/blob/main/docs/README.md>. When a rule ID appears, such as EXE-07, look it up in [Rules](https://github.com/bezmoradi/proctor/blob/main/docs/reference/rules.md). Check what the installed build supports with `proctor version --features` before relying on a feature the docs name.

## The rule that matters most

Never weaken a specification to make a run pass. When a scenario fails, the application or the environment is wrong until shown otherwise: fix it there. These are weakenings, and `proctor diff` lists each one ([kinds](https://github.com/bezmoradi/proctor/blob/main/docs/reference/diff.md#proctor-diff-kinds)):

- removing or loosening an assertion, such as `equal` becoming `present`, or removing a step, a scenario or a table row;
- adding a waiver: `no_state_check`, or `waive` for FIX-05, HTTP-09 or EXE-09;
- moving a verification step into setup or cleanup;
- raising a `timeout` or a `wait`, giving `eventually` longer or `consistently` and `never` less time, or lowering a `repeat`;
- pointing a step at another driver, or widening a driver's policy;
- dropping an approved transcript or log comparison.

Also listed, as protected changes a code owner must approve: an edited approved transcript, a binding kept under `proctor/`, and every other file there. Don't hand-write approved files; `proctor approve` writes them after a person reads them.

If the agreed behavior really changed, change the specification openly and say in the pull request which weakening it makes and why. Before finishing a task that touched `proctor/`, run:

```sh
proctor diff --base origin/main --working-tree --brief
```

It prints one `PROCTOR WEAKENING:` line per weakening, nothing when no protected file changed. Restore each one you didn't mean, and explain each one you did ([Coding agents](https://github.com/bezmoradi/proctor/blob/main/docs/guides/agents.md)).

## Adopting Proctor

- `proctor init` in the repository root writes `proctor/proctor.yaml` (drivers and identities), `proctor/manifest.yaml` (every specification file; an unlisted YAML file under `proctor/` is refused, INT-05), `proctor/specs/health.yaml` and the binding `proctor/environments/local.yaml`. See the [quick start](https://github.com/bezmoradi/proctor/blob/main/README.md#quick-start) and [Concepts](https://github.com/bezmoradi/proctor/blob/main/docs/concepts.md).
- The binding says where the application runs and names the environment variables that hold credentials; never put a secret in it or in a specification ([Configuration](https://github.com/bezmoradi/proctor/blob/main/docs/reference/configuration.md)).
- To have `proctor run` start and stop the application, declare `environment` with `prepare`, `up` and `down` scripts built on the environment kit ([Environments](https://github.com/bezmoradi/proctor/blob/main/docs/guides/environments.md), [Parallel instances](https://github.com/bezmoradi/proctor/blob/main/docs/guides/parallel-instances.md)).
- Fake the services the application calls with Proctor's simulators, such as `proctor-sim-http` read by the `stub` driver, and local emulators; never point a suite at a real third-party service or a real cloud account ([Drivers](https://github.com/bezmoradi/proctor/blob/main/docs/reference/drivers.md)).
- `requires` in `proctor.yaml` names the Proctor version and every feature the suite uses; `validate` refuses a used feature the list leaves out and prints the block to paste (INT-22, [Requirements](https://github.com/bezmoradi/proctor/blob/main/docs/guides/install.md#requirements)).
- For CI, follow [Authoritative mode](https://github.com/bezmoradi/proctor/blob/main/docs/guides/ci-github.md); local results are never authoritative.

## Writing specifications that pass integrity

Read [Writing specifications](https://github.com/bezmoradi/proctor/blob/main/docs/guides/specifications.md) and the [Specification reference](https://github.com/bezmoradi/proctor/blob/main/docs/reference/specifications.md). Validation has no warnings; each of these refuses the files (exit 3):

- Every act needs a later state check that reads what it changed (EXE-07): after a POST, read the record back, through the same target or one a `relations` entry says shows it. A status code alone isn't evidence, and a 2xx step must assert more than its status (EXE-03).
- Every value a scenario writes and later matches holds `${run.id}` or a saved value, so what an earlier run left can't match (FIX-05).
- A destructive request on a fixed target needs an earlier read of that target, its guard (EXE-09).
- A setup step's operation must also be exercised by a verification step, or have its state checked by one (FIX-08).
- Assert exact values with `equal`. For values that change per run, save them and assert them later, or use `matches` (an anchored RE2 pattern, never one that matches empty text, EXE-12), `excludes` or `differs` ([Matchers](https://github.com/bezmoradi/proctor/blob/main/docs/reference/specifications.md#matchers)).
- Only an observing step can wait with `eventually` (TIME-11); keep windows and `timeout` as short as the behavior allows ([Step timeouts](https://github.com/bezmoradi/proctor/blob/main/docs/guides/specifications.md#step-timeouts)).
- A waiver needs a true written reason and shows in every diff; add one only when the rule can't apply, never to silence a finding.

## Running and reading results

- `proctor validate` checks everything without contacting the application; run it after every edit.
- `proctor run --binding proctor/environments/local.yaml` runs against an application you started; `proctor run` alone uses `environment`. `--only ID` and `--rerun-failed REPORT` run a selection, `--report FILE` keeps the JSON report ([Commands](https://github.com/bezmoradi/proctor/blob/main/docs/reference/cli.md)).
- The `RESULT:` line ends with the exit code: 0 passed, 1 a scenario failed, 2 an infrastructure error, 3 invalid input, 4 an integrity violation. FAIL means the application didn't do what the specification says; ERROR means the check couldn't be completed; NOT_RUN means nothing was sent, with a reason ([Reports and exit codes](https://github.com/bezmoradi/proctor/blob/main/docs/reference/reports.md)).
- `proctor report failed --report FILE` lists what didn't pass, and `proctor report show ID --report FILE` shows one scenario's steps with expected and actual values.
- `proctor mutate` checks that the specifications catch declared defects; a surviving mutant is a behavior nothing checks ([Mutation testing](https://github.com/bezmoradi/proctor/blob/main/docs/guides/mutation-testing.md)).
- `proctor diff --base REV --head REV`, or `--working-tree`, lists every protected change, weakenings first ([`proctor diff`](https://github.com/bezmoradi/proctor/blob/main/docs/reference/diff.md)).
