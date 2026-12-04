# Authoritative mode

```sh
proctor run --authoritative --config proctor/proctor.yaml \
  --binding "$RUNNER_TEMP/binding.yaml" --pr-head "$PR_HEAD_SHA" --report "$RUNNER_TEMP/report.json"
```

In this mode Proctor:

- reads every protected input from the tested commit, not the working tree;
- takes the base from GitHub's test merge commit, after checking that its second parent is the pull request head, or with `--base` refuses a base that hasn't exactly one merge base with the tested commit (exit 4, INT-09);
- lists every protected change as "approval required";
- asks GitHub's API for CODEOWNERS errors at the base, so CODEOWNERS must be merged before the first pull request it checks (see [First pull request](#first-pull-request));
- requires the job's GitHub Actions OIDC token and verifies it against GitHub's published keys, so a job without one, such as a pull request from a fork, can't give an authoritative result (MODE-03);
- reports whether the workflow that ran differs from the base branch's;
- refuses to run unless the binding names what the run tests (REP-11): an `image` (or each entry of `images`) with equal `built_digest` and `running_digest`, for a service a [compose job](#a-suite-with-one-shot-jobs) runs `images.<service>.built_digest` alone, which every such service needs, or, for a suite whose cli commands run the project's own program, `programs`, each entry naming a file with the SHA-256 the build gave (see [A cli suite](#a-cli-suite)). Proctor only compares the image digests, so the trusted job that writes the binding must read them itself, the built one from its build and the running one from the started container, as the reference workflow does; a program's SHA-256 Proctor reads from the file itself;
- with `--base-environment` instead of `--binding`, starts the environment itself with the base commit's environment scripts, copied outside the checkout, never the tested commit's (see [The environment from the base commit](#the-environment-from-the-base-commit));
- takes each repository driver's `command`, `image` and `operations` from the base commit's `proctor.yaml` and its folder from the base commit's Git objects, and runs it in that image, or without one on the job's host with a new `HOME` and `TMPDIR`, never the tested commit's driver; a driver the base doesn't have isn't started ([In authoritative mode](repository-drivers.md#in-authoritative-mode));
- refuses a repository driver whose folder, at the base or in the tested commit, holds anything but regular files and folders, or a `.gitattributes` or `.gitignore` (INT-21);
- refuses a stub, wsstub, grpcstub, oidcstub or mailstub driver whose policy doesn't name the file its sim serves (exit 4, SIM-01; [The file a sim serves](../reference/drivers/fakes.md#the-file-a-sim-serves)), and an http, mcp, browser or ws driver with `sim_target: true` (exit 4, SIM-02);
- with a cli driver, refuses a binding that gives it no `wrapper` (exit 3, MODE-06), and starts no cli command while the tested commit makes a protected change or changes a file a command names, until `--approved-head` names the tested head (exit 4, INT-23); see [A cli suite](#a-cli-suite);
- with a compose driver, runs each one-shot job itself, in the image the binding pins, from the service the base commit's Compose files define, and refuses Compose files inside the checkout (exit 3, MODE-01); see [A suite with one-shot jobs](#a-suite-with-one-shot-jobs);
- with `--earlier-reports DIR`, says which earlier attempts of the same workflow run failed a scenario for the same commit and inputs, which makes [the verdict](#the-verdict) reject a passing re-run (see [Re-runs](#re-runs)).

In the reference workflow, what the pull request can change and what comes from the base commit:

```mermaid
flowchart TB
  subgraph tested["Tested commit: the pull request's test merge"]
    code["application source"]
    specs["proctor/: specifications, proctor.yaml, approved files"]
  end
  subgraph base["Base commit"]
    env["proctor/env/, proctor/environments/: the environment"]
    drvsrc["proctor/drivers/: repository driver source"]
    pins["proctor.yaml: environment, driver commands, images and operations"]
  end
  release["pinned Proctor release, checked by SHA-256"]
  code -->|"build job"| image["image"]
  specs --> proctor["proctor run --authoritative --base-environment"]
  env -->|"copied outside the checkout"| proctor
  proctor -->|"the base's up script"| app["running application"]
  image --> app
  drvsrc -->|"copied outside the checkout"| proctor
  pins --> proctor
  release --> proctor
  proctor -->|"steps, through the drivers"| app
  proctor -->|"JSON report"| verdict["verdict job: the required check"]
```

A pull request's change to the environment, the drivers or their pins takes effect only once it is merged; its change to the specifications is listed as "approval required".

It always writes the JSON report and a job summary. A binding inside the checkout is refused, and so is an `--env-file` there, the file of `NAME=value` lines a local run can read the binding's variables from (MODE-01); one outside the checkout, written by the trusted job, is read as in a local run. Nothing runs while any of these checks fails. To try all of this before the first pull request, see [Rehearsing a run](#rehearsing-a-run).

These checks hold only while the pull request's code can't act as root on the job's host. An application that mounts the host's Docker socket can, and then it can rewrite the report or read the job's tokens; run such an environment off the job's host (see [Adapting it](../../examples/github/README.md#adapting-it)).

GitHub must be configured so that nothing merges without the check and a code owner's approval:

- CODEOWNERS on the protected folder, all of `.github/`, and the CODEOWNERS file itself;
- required code-owner review with at least one required approval (with 0, GitHub doesn't enforce code-owner review), stale approvals dismissed, approval of the most recent push required, and no bypass for administrators;
- the workflow's aggregator job as the required status check, pinned to the GitHub Actions app, so a status posted with a person's token can't satisfy it;
- branches up to date before merging;
- actions pinned by commit SHA, and each job's token limited to the `permissions` it needs.

Code owners and branch protection in a private repository need a paid GitHub plan. [`examples/github/README.md`](../../examples/github/README.md) gives these settings as a branch protection request and the results of testing them.

The reference workflow ([`examples/github/proctor.yml`](../../examples/github/proctor.yml)) builds the image in one job and verifies it in another, with a pinned Proctor release whose signed provenance and checksums it checks. The verify job takes the base and the change kind from the [GitHub event](#the-github-event). A third job, `verdict`, is the required check: [`proctor report verdict`](#the-verdict) fails it if any prerequisite failed or was skipped, or the report isn't a passing authoritative one for this commit and attempt.

Copy `examples/github/` as its README says, and pin `PROCTOR_VERSION` and `PROCTOR_SHA256` to a release, which the workflow installs with the `setup-proctor` action (see [In CI](install.md#in-ci)). The workflow handles `merge_group` too. It has Proctor start the disposable environment with `--base-environment`, from the base commit's scripts, never the pull request's, so merge an environment change before the change that needs it. Its binding marks the environment `disposable: true`.

## The environment from the base commit

```sh
proctor run --authoritative --base-environment --config proctor/proctor.yaml \
  --environment-var "APP_IMAGE=$IMAGE" --environment-var "APP_BUILT_DIGEST=$BUILT" \
  --github-event --report "$RUNNER_TEMP/report.json"
```

With `--base-environment` in place of `--binding`, Proctor starts the environment of [`environment`](parallel-instances.md#start-the-environment-from-proctor) itself, from the base commit, never from the tested one (feature `run.base_environment`):

- Once every check above has passed, it copies `proctor/` and each `protected_paths` entry of the base's `proctor.yaml` from the base commit's Git objects, not the working tree, into a new folder outside the checkout, `base-<random>` in the checkout's folder under `$TMPDIR/proctor-instances/<name>/` ([Start the environment from Proctor](parallel-instances.md#start-the-environment-from-proctor)), each file with the executable bit of its Git mode, and deletes the folder when the run ends. A symbolic link, a submodule or any other entry there that isn't a regular file is refused before anything starts (exit 4, INT-13).
- The base is the one the run checks against: `--base`, the first parent of the test merge with `--pr-head`, or with `--github-event` the base it takes from the [GitHub event](#the-github-event), so the environment always comes from the commit the protected changes are listed against. It takes `environment` from that base's `proctor.yaml`, not the tested commit's: its scripts, its `binding` and its `name`. A base without `environment`, or whose `environment` fails ENV-01, is refused (exit 3, ENV-07), so merge the environment before the pull requests that need it, as with repository drivers.
- It runs the copy's `prepare`, if there is one, then `up` on one instance, the lowest free number, then the scenarios, then `down`, as a local run with `environment` does, and always runs `down` after an `up` that started, also when the run fails or is interrupted. The scripts run in the copy's root, so `proctor/environments/compose.yaml` or `$(dirname "$0")` names the base's file, and `PROCTOR_CHECKOUT` names the tested checkout, for what they need from it.
- The scripts get only `PATH`, `HOME`, `TMPDIR`, `USER`, `LOGNAME`, `LANG` and `LC_ALL` of Proctor's environment, and, when they are set, Docker's `DOCKER_HOST`, `DOCKER_CONTEXT`, `DOCKER_CONFIG`, `DOCKER_CERT_PATH`, `DOCKER_TLS_VERIFY` and `XDG_RUNTIME_DIR`, as a [repository driver's command](repository-drivers.md#a-command-on-this-machine) does, so `docker` in the scripts reaches the daemon Proctor's own calls reach, on a host with rootless Docker, colima or a remote daemon too; then the variables Proctor sets for them, and each `--environment-var NAME=VALUE`, or `NAME`, which passes on Proctor's own value and wins over one of those. No other variable of the job, such as `GITHUB_TOKEN` or the OIDC request token, reaches them or what they start. Pass what the trusted job built from the tested commit this way, such as an image and its digest or a program's path, never by editing a file. A name that isn't letters, digits and `_`, one Proctor sets for the scripts itself (`PROCTOR_INSTANCE…`, `PROCTOR_ENV_FILE`, `PROCTOR_SHARED_DIR`, `PROCTOR_KIT_DIR`, `PROCTOR_CHECKOUT` and `PROCTOR_MUTANT…`), one given twice, and a `NAME` that isn't set are refused (exit 3, ENV-07).
- The binding is the one the base's `up` writes. After `up`, and before any driver starts, Proctor checks it as it checks `--binding`: outside the checkout (MODE-01), naming what the run tests (REP-11), with a cli `wrapper` (MODE-06). A binding that fails runs `down` and nothing else, so a base script that doesn't take the build's subject, such as one from before the variable the workflow passes, fails REP-11 instead of testing something else.
- An `up` that fails makes every scenario NOT_RUN `instance_not_started` (exit 2), with the end of the script's log on the terminal and in the report; a failing `down` exits 2 too. The report's `trust.environment` is `base` (`binding` with `--binding`), and `instances` holds the scripts' runs, in the form a local environment run's report gives them ([Instances](../reference/reports.md#instances)).
- `--env-file` doesn't go with it, and `--environment-var`, `--up-timeout` and `--down-timeout` go only with it (exit 3, ENV-07).

What runs from the tested commit is what the scripts start from it: the image or program the build job built, and anything they read through `PROCTOR_CHECKOUT`. Start it where it can't act on the job's host, in a container or through the cli `wrapper`, never as a process of the scripts on the host, where it would run as Proctor's user and could change the report, the copy and `proctor` itself. A [rehearsal](#rehearsing-a-run) runs all of this on your machine.

## First pull request

Authoritative mode takes some inputs from the base commit, never from the tested one, so the pull request that adds them can't pass on them. Before `verdict` can pass, the target branch must already hold:

- a CODEOWNERS file (`.github/CODEOWNERS`, `CODEOWNERS` or `docs/CODEOWNERS`). Proctor asks GitHub for its errors at the base, and with none there it exits 4 (INT-11), saying so; `protected_owners` is checked against the base's file too;
- each repository driver: its `command`, `image` and `operations` in the base's `proctor.yaml`, and its folder under `proctor/drivers/`. A driver the base doesn't have isn't started, and every scenario that uses it is NOT_RUN `driver_not_in_base` (exit 2);
- with `--base-environment`, as in the reference workflow, `environment` in the base's `proctor.yaml` and its scripts; without them the run exits 3 (ENV-07).

The workflow file can come in the same pull request, but the report then says `trust.workflow_changed: true`, and the job summary that the result isn't authoritative until that change is approved.

So adopt authoritative mode in two steps. First merge a pull request that adds CODEOWNERS, the environment and any repository drivers, before `verdict` is a required check: its own `verdict` fails with INT-11, so it merges on a code owner's review alone. Then require `verdict`; from the next pull request on, it can pass.

Without `protected_owners` in `proctor.yaml`, the run prints one `UNOWNED` line with the number of protected files, since it has no owners to check CODEOWNERS against; set it to list each protected file whose CODEOWNERS rule names none of them (OD-16).

## A cli suite

A suite whose cli commands run the project's own program, with no application image or Compose, uses the reference workflow's three jobs and an `approval` job; [`examples/github/proctor-cli.yml`](../../examples/github/proctor-cli.yml) is the workflow:

- **approval**, with only `pull-requests: read` and no checkout, asks GitHub for the pull request's `reviewDecision` and head, and outputs `approved: true` only when the decision is `APPROVED` for the head this run tests. That counts as a code owner's approval only with the branch protection below: code-owner review required, stale approvals dismissed and approval of the latest push required. A merge group counts as approved, since only pull requests that met those rules can join one. The workflow also runs on `pull_request_review`, so an approval or a dismissal starts it again.
- **build** builds the tested program from the tested commit, in a job of its own with only `contents: read`, and outputs its SHA-256.
- **verify** checks the downloaded program against that SHA-256, puts its folder on `PATH`, so the cli commands' `program` resolves to it, pulls the image the commands run in, pinned by digest, and gives the binding the release's [`proctor-sandbox`](../reference/drivers/programs.md#proctor-sandbox) as the wrapper, which runs whatever it is given only in a container: no network, a read-only root, every capability dropped, `no-new-privileges`, the runner's user, the checkout mounted read-only at its own path, the program's folder mounted read-only at its own path, one scratch folder writable (`$RUNNER_TEMP/work`, which is also Proctor's `TMPDIR`, so a command that reads back what another wrote finds it), and none of the job's variables. The binding names it, `drivers: { cli: { wrapper: [<dist>/proctor-sandbox, --image, <image>@sha256:<digest>, --ro, <checkout>, --ro, <program's folder>, --rw, <scratch folder>, --] } }` under the cli driver's name in `proctor.yaml`, so every command runs through it ([CLI checks](../reference/drivers/programs.md#cli-checks)), and names the program as the run's subject, `programs: { mytool: { path: <the downloaded file>, built_sha256: <the build's SHA-256> } }`; Proctor reads the file's SHA-256 before anything runs and refuses a mismatch (REP-11). A program that runs from an image built in the build job gives the image's digests as `image` instead. Proctor, a pinned release, runs on the host, with `--received` outside the scratch folder, and with `--approved-head`, the pull request head or, for a merge group, the tested commit, when `approval` said so.
- **verdict** is the reference workflow's: the required check, which accepts only a passing authoritative report for this commit and attempt whose cli commands ran in `proctor-sandbox` (`--proof sandbox`, [The verdict](#the-verdict)).

The wrapper is what keeps the tested commit off the job's host. The driver passes it each command's program as the path it resolved, then the arguments, so the container must see every program at the same path: the checkout's files through its mount, the tested program through its folder's, and a system program such as `sh` in the image. It starts in the command's folder, which must be inside a mounted one, with only the command's variables, `PATH`, `HOME` and `TMPDIR`; pass on with `--env NAME` any variable a command lists in `env` that the container needs. With `proctor-sandbox` from the same release as `proctor`, the report says `proof sandbox: proven` and what the container takes away; the example's `verdict` requires it, so a binding that loses the sandbox fails the check. Any other wrapper is `sandbox: unproven`, and then the job alone vouches for what it isolates:

- **No command runs on the job's host.** Authoritative mode reads `proctor.yaml` and the specifications from the tested commit, so a pull request can change a command to anything, such as `sh -c …`. Proctor refuses a binding without a wrapper for each cli driver (MODE-06). Through the wrapper that runs in the container too, which sees only the read-only checkout, the program's folder and the scratch folder; on the host it could read the job's tokens from the environment of Proctor or the runner, which the same user can read under `/proc`, reach the network, and rewrite the verifier, the binding or the report. Proctor refuses a wrapper inside the checkout (MODE-01), checks its SHA-256 before every run, and names it with that SHA-256 in the report's `proof wrapper`.
- **Nothing the pull request changed runs before a code owner approves it.** The container is only as strong as Docker's isolation, so Proctor doesn't rely on it alone: while the tested commit makes any protected change, or changes a repository file that a cli command's `program` or fixed `args` name, protected or not, an authoritative run starts no cli command and exits 4 (INT-23), listing each such file as `CLI FILE CHANGED`. So every command that starts, with the scripts under the protected folder, the specifications that choose its arguments and every file it names, is either the base's, reviewed when it merged, or one a code owner approved. Once a code owner approves, the run with `--approved-head` runs the tested commit's commands, and its report says `trust.cli_commands: approved`. Proctor can't check the approval itself, so `approval` must; an `--approved-head` naming any other commit than the tested head is refused (INT-23). What a command runs or reads without naming it, such as the application's source that `go run ./cmd/mytool` builds, isn't covered, which is what the wrapper is for. Authoritative mode never runs the tested commit's environment scripts, and the binding's `programs` are only hashed.
- **The verify job holds nothing worth taking.** It needs only `contents: read` and `id-token: write`, and no cloud role or other service may trust this workflow's OIDC tokens, since code in the job can request one for any audience. Keep it so even with the wrapper, since a mistake in the wrapper puts the commands back on the host.
- **A command doesn't outlive its deadline.** At the deadline the driver sends SIGTERM and then SIGKILL to the wrapper's process group; `docker run` passes SIGTERM on to the container, but a container whose `docker run` was killed keeps running. `proctor-sandbox` removes it within a second or two then, so nothing a command started runs on; a wrapper of your own must do the same.

A command with `network: none` also runs the wrapper without network, which `docker` doesn't need, since it reaches Docker through its socket. On Ubuntu 24.04, AppArmor may refuse the unprivileged user namespaces that need, and the run then stops with CLI-06; `sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0` in a step before Proctor allows them for the rest of the job.

To check what the program wrote, read the scratch folder with the [fs driver](../reference/drivers/programs.md#file-checks), which runs on the host but reads only inside its roots and never follows a link the program left there, rather than with a cli command that runs a shell reader, which runs on the host too and follows any link it doesn't check for.

A suite with a cli driver beside an application image needs the same wrapper and `approval` job in [`examples/github/proctor.yml`](../../examples/github/proctor.yml), which has neither, since its suite has no cli driver.

The container's start counts in each step's `$.duration_ms`; see [CLI checks](../reference/drivers/programs.md#cli-checks). Proctor's own self-check ([`.github/workflows/proctor.yml`](../../.github/workflows/proctor.yml)) uses a verifier built from the base commit instead of a release, since the program it tests is Proctor, and the owner's `review-override` label as the approval.

## A suite with one-shot jobs

An application made of one-shot jobs, each scenario running a job once, as a nightly invoice run or an import does, uses the reference workflow ([`examples/github/proctor.yml`](../../examples/github/proctor.yml)) with the [compose driver](../reference/drivers/programs.md#compose-jobs) instead of cli commands, so it needs no `wrapper` and no `approval` job:

- **build** builds the job's image from the tested commit and outputs its ID, as for an application image.
- **verify** loads the image and runs `proctor run --authoritative --base-environment`, passing the image and its ID with `--environment-var`. The base commit's `up` starts the project and writes the binding: the project, its Compose files from the base's copy outside the checkout, and `images.<service>: { built_digest: <the ID> }` for each job's service, after checking that the image it was given has that ID, as the reference `up.sh` checks the application image ([The environment from the base commit](#the-environment-from-the-base-commit)).
- **verdict** is the reference workflow's, with `--proof job_container --proof pinned_image`, so a report whose jobs ran unpinned, or that no compose driver wrote, fails the check ([The verdict](#the-verdict)).

Proctor, not a command from the tested commit, makes the `docker` call, so nothing the pull request changes runs on the job's host: the tested commit chooses only the image's content, which the binding pins by ID, and the arguments its specifications pass, which reach only the container. The service the job runs, with its environment, networks and mounts, comes from the base commit's Compose files, and the driver refuses one that could reach the host, such as one that is privileged, mounts Docker's socket or a host folder, or shares the host's network (COMPOSE-03). So a pull request that changes the specifications or `proctor.yaml` runs its jobs before a code owner approves it, as an application image runs, without `--approved-head` (INT-23 covers only cli commands). A job's network reaches what the base's Compose files let it reach, as the application's services do. [Started jobs](../reference/drivers/programs.md#started-jobs) run the same way, and a job's [`outputs`](../reference/drivers/programs.md#job-outputs) are copied into the binding's `outputs_dir`, which the base's `up` names under the instance's folder, by the driver, not by a command of the tested commit.

## Deciding approval in the verdict

The reference workflows leave approval to GitHub: code-owner review of the protected files is required, so `verdict` reads only whether the report passed. A verdict that decides for itself whether a pull request needs approval, such as one that lets a label stand in for a review, must not take that from the report's `trust.approval_required`: the report is written on the verify job's host, which code a [wrapper](#a-cli-suite) failed to contain could reach, so the report can say `false`. Compute it in a job that runs nothing from the pull request, from the commits alone, with a pinned Proctor or one built from the base commit:

```sh
proctor diff --github-event --json | jq -e '.protected_changes == 0'
```

`proctor diff` reads only Git objects, starts no driver and runs nothing from the commits; `--github-event` compares the checked-out commit with the [event's base](#the-github-event). Check out with `persist-credentials: false` and `fetch-depth: 2`, so the test merge's parents are there (`0` for a merge group). GitHub's list of the pull request's changed files is another source, if the verdict matches it against the protected folder and `protected_paths` as Proctor does. Pass the count to the verdict as `proctor report verdict --protected-changes N`, which fails when the report's `summary.protected_changes` differs from it. Proctor's own workflow counts the changes so in its `approval` job and decides the approval there from the owner's label.

The verdict still takes the report's `result` as the run's: with every cli command in the wrapper's container and INT-23 keeping unapproved changes from starting any, only code a code owner reviewed runs on the verify job's host, apart from what a command runs without naming it, and a forged report would need code that escaped the container. That is what the verdict trusts, with the checks Proctor made before the run.

## The GitHub event

A workflow needs the base to compare with, and in authoritative mode the pull request head, from the event that started it. Proctor reads them itself from `GITHUB_EVENT_NAME`, `GITHUB_EVENT_PATH` and `GITHUB_SHA`, so the workflow needs no script of its own:

- `proctor ci base` prints the base, for steps before the run that need it, such as taking files from the base;
- `proctor run --authoritative --github-event` and `proctor diff --github-event` take the commits from the event instead of `--pr-head` or `--base`, and the change kind from the pull request's `proctor:` label ([Change kind](#change-kind)) instead of `--change-kind`, which they refuse beside it (exit 3, MODE-07).

| Event | Base | Checked |
|---|---|---|
| `pull_request`, `pull_request_review` | the first parent of GitHub's test merge, the checked-out commit | its second parent is the event's `pull_request.head.sha`, which the run takes as `--pr-head` |
| `merge_group` | `merge_group.base_sha` | `merge_group.head_sha` is `GITHUB_SHA`; the base is an ancestor of the checked-out commit and not that commit itself |
| `push` | `before` | `after` is `GITHUB_SHA`; the base is an ancestor of the checked-out commit and not that commit itself, so a force push is refused; a push that created the branch, whose `before` is all zeros, has none and is refused |

Every event also needs the checked-out commit, or `run --commit` or `diff --head`, to be `GITHUB_SHA`. An event other than these, such as `pull_request_target` or `workflow_dispatch`, an event file that is missing, a symbolic link, not one JSON object, or without the fields above, or a commit that isn't a full ID, exits 3 (MODE-07); a commit the clone doesn't have, a second parent that isn't the pull request head, or a base that isn't an ancestor exits 4 (INT-09). Check out with `fetch-depth: 2` for a pull request, so the test merge's parents are there, and `0` for a merge group or push.

The event file is a file on the job's host that any process of the runner's user can rewrite. Proctor trusts it only as far as nothing from the pull request has run on that host before it is read. The reference workflows read it before anything from the pull request runs there: `proctor ci base` right after the checkout and the release's install, and the run before it starts any driver, with the application and the cli commands only ever in containers. A step that runs the pull request's code on the host earlier, such as a build or a test, could point the base at the tested commit, so that no protected change shows; read the event before it, or in another job, and pass the commits on with `--pr-head` or `--base`. With the job's OIDC token, `run --authoritative --github-event` also checks that the token's `event_name` claim is `GITHUB_EVENT_NAME` (MODE-03). No claim names the base: a pull request's comes from the test merge's parents, which the run checks, but a merge group's `base_sha` and a push's `before` are as good as the file they are read from.

## The verdict

The required check's job runs one command, so every pipeline checks the report the same way:

```sh
proctor report verdict --github --needs "$NEEDS" --proctor-version "$PROCTOR_VERSION" \
  --report "$RUNNER_TEMP/report/report-$GITHUB_RUN_ATTEMPT.json"
```

with `NEEDS: ${{ toJSON(needs) }}` in the step's `env`. It accepts the report (exit 0) only when all of these hold, and otherwise prints every one that doesn't (exit 1), as `::error::` lines when `GITHUB_ACTIONS` is `true`:

- the report is a regular file, not a symbolic link, holding exactly one JSON object; a missing or unreadable report, or one that isn't one object, exits 3 with the reason;
- its `mode` is `authoritative`, or with `--mode local` `local`; a rehearsal never passes;
- `result` is `passed` and `exit_code` 0, it isn't `aborted`, it has no `selection` (an `--only` or `--rerun-failed` run), it lists at least one scenario and every one is PASS, as many as `summary.scenarios` counts, and it has no `violations`, `errors` or `summary.integrity_violations`;
- in authoritative mode, `trust.workflow_identity` is a verified identity whose `sha`, `run_id` and `run_attempt` are the report's `provenance.tested_commit`, `ci_run_id` and `ci_run_attempt`;
- in authoritative mode, `earlier_attempts.status` isn't `failed`: no earlier attempt of the same workflow run had a scenario FAIL on the same tested commit and inputs, and a report from attempt 2 or later checked its earlier attempts (`earlier_attempts` present and not `not_checked`, so the workflow passed `--earlier-reports`) ([Re-runs](#re-runs)), feature `report.verdict_earlier_failures`;
- with `--commit SHA`, the report tested that commit: `provenance.tested_commit`, or in a local report `provenance.commit` with `provenance.worktree_dirty: false`, so a local run in CI is tied to the commit the job checked out, with nothing changed or added beside it that Git doesn't ignore;
- with `--run-id` and `--run-attempt`, authoritative only, it comes from that run and attempt;
- with `--proctor-version V`, `provenance.proctor_version` is `V`, a leading `v` ignored, so the report comes from the release the workflow pinned;
- with `--protected-changes N`, authoritative only, `summary.protected_changes` is `N`, the count a trusted job found with `proctor diff` ([Deciding approval in the verdict](#deciding-approval-in-the-verdict));
- with `--needs JSON`, GitHub's `needs` context, every job in it has the result `success`; a skipped or cancelled job fails it.
- with `--proof NAME`, which can be repeated, at least one driver in `drivers[]` reports that proof and every one that does reports it `proven`: `--proof sandbox` fails a cli run whose commands didn't run in [`proctor-sandbox`](../reference/drivers/programs.md#proctor-sandbox), as the cli example's verdict requires, and `--proof job_container --proof pinned_image` one whose compose jobs didn't run, or ran an image the binding didn't pin ([A suite with one-shot jobs](#a-suite-with-one-shot-jobs)).

`--github` takes `--commit` from `GITHUB_SHA` and, in authoritative mode, `--run-id` and `--run-attempt` from `GITHUB_RUN_ID` and `GITHUB_RUN_ATTEMPT`. A bad flag value exits 3. The verdict can only judge what the report says: whoever can write the report on the verify job's host can write one that passes, which is why that host must never run the pull request's code ([A cli suite](#a-cli-suite)).

## Rehearsing a run

`proctor run --authoritative --rehearse` runs an authoritative run on your machine, so a failure only this mode finds, such as CLI-04 on the tested commit, a refused binding or subject (MODE-01, MODE-06, REP-11), a change that needs `--approved-head` (INT-23), a stub without its route file (SIM-01), a repository driver the base doesn't have, or a protected change, shows before the first pull request does:

```sh
proctor run --authoritative --rehearse --binding /tmp/binding.yaml --base main --report /tmp/report.json
```

It takes the flags the workflow passes, `--env-file`, `--base-environment`, `--environment-var` and `--earlier-reports` included, runs every check above and then the scenarios, and skips only what GitHub alone can answer: the job's OIDC identity (MODE-03), with it whether the workflow changed (MODE-04), and GitHub's CODEOWNERS check (INT-11). OD-16 still reads the base's CODEOWNERS file. A rehearsal is never authoritative:

- its header and `RESULT` line say `rehearsal, non-authoritative`, and it lists each skipped check as `SKIPPED`;
- its report has `mode: rehearsal`, `trust.reason`, the skipped checks in `trust.skipped`, and `skipped` for `trust.workflow_identity` and `trust.workflow_changed`, so a verdict that accepts only `mode: authoritative` with a verified identity, as the reference ones do, refuses it, and `--earlier-reports` ignores it;
- it writes no job summary, and is refused when `CI` or `GITHUB_ACTIONS` is set (exit 3), so a CI job can't run it in place of the authoritative run.

Its exit codes are an authoritative run's.

## Re-runs

Anyone with write access can re-run a failed job, and a passing re-run would replace the failure in the merge check. Re-running until green hides real failures, so the verdict refuses it: a scenario that FAILed once on a commit, with a value the application got wrong, isn't made right by a later attempt that passed. The reference workflow uploads each attempt's report as the artifact `proctor-report-<attempt>`, and on a re-run downloads the earlier ones into a folder outside the checkout and passes it with `--earlier-reports`. Proctor then lists, in the report's `earlier_attempts`, on the terminal and in the job summary:

- each earlier attempt that recorded a scenario FAIL for the same run, tested commit and input hashes, the binding's left out, with the failing scenario IDs (an ERROR or an integrity violation doesn't count);
- each earlier attempt without such a report, as `unknown`, never as clean;
- each file in the folder it ignored, with the reason: another run, commit or input hashes, a later attempt, a symbolic link or anything but a regular file, more than 64 MiB, or not an authoritative report.

The run's result and exit code don't change, but [`proctor report verdict`](#the-verdict) rejects a report whose `earlier_attempts.status` is `failed` (exit 1, REP-13), naming each earlier attempt and the scenarios it failed:

```text
REJECTED (report-2.json, REP-13): 1 unmet condition
  an earlier attempt of this workflow run had a scenario FAIL on the same tested commit and inputs (attempt 1 failed USR-004; REP-10), and a passing re-run doesn't replace a real failure: fix what failed, in the application, or in proctor/ if the agreed specification is what's wrong, where proctor diff shows it, and push; the new commit's run starts with no earlier attempts
```

"The same" means what `earlier_attempts` matches on: the same repository, workflow run and tested commit, and the same input hashes in `provenance.sha256` but the binding's. The binding isn't compared, since a re-run that builds the image again writes another digest into it, while the change under test is the same commit's; the protected inputs come from that commit, so they differ only when the run read other files, such as another `protected_paths` entry. Only a FAIL counts: an attempt that only had ERROR or NOT_RUN scenarios, such as one whose environment didn't start, checked nothing, so a re-run after it passes as usual, and so does one after an attempt left as `unknown`, whose report the folder doesn't hold. A new commit gets a new workflow run with no earlier attempts; [Reading a failed run](failures.md) says how to find what failed. Proctor needs no token or API call for this. A folder inside the checkout, or the flag in local mode, exits 3.

## Change kind

A pull request can claim what kind of change it is, and Proctor fails it when its protected changes don't fit the claim:

| Kind | Fails when |
|---|---|
| `refactor`, `docs` | any protected file changed |
| `fix` | anything but additions: a weakening, a changed expected value or request, a moved assertion, a specification file that doesn't parse, or a changed protected file other than specification files, new manifest entries and new approved files (so a `proctor.yaml` change fails a fix) |
| `feature`, or no kind | never; every protected change still needs code-owner approval |

```sh
proctor diff --base main --head HEAD --change-kind fix
```

The kind is only a claim, so it can add a failure and never removes one: `feature` keeps today's rules. `proctor diff` exits 4 on a mismatch and lists each one with its place; `proctor run --authoritative` reports each as a `CHG-02` integrity violation and runs nothing. An unknown kind exits 3. With `--github-event`, as in the reference workflow ([`examples/github/proctor.yml`](../../examples/github/proctor.yml)), the pull request's label `proctor:refactor`, `proctor:docs`, `proctor:fix` or `proctor:feature`, in any letter case, sets the kind; two `proctor:` labels, or one naming no kind, exit 3 (CHG-03) and nothing runs. The report's `change_kind` and the job summary record the kind and the label it came from (`source: label`); without `--github-event`, pass `--change-kind KIND --change-kind-source label`. Anyone who can label the pull request can pick the kind, and Proctor judges only the protected files, not the application code.

## The OIDC token

- The OIDC token must have audience `proctor` and be signed with RS256 by a key of at least 2048 bits, with 60 s of clock skew allowed; a missing token, one that doesn't verify, and one naming another commit, repository, run or attempt exit 4 (MODE-03).
