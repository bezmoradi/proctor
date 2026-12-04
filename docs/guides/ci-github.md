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
- refuses to run unless the binding names what the run tests (REP-11): an `image` (or each entry of `images`) with equal `built_digest` and `running_digest`, or, for a suite whose cli commands run the project's own program, `programs`, each entry naming a file with the SHA-256 the build gave (see [A cli suite](#a-cli-suite)). Proctor only compares the image digests, so the trusted job that writes the binding must read them itself, the built one from its build and the running one from the started container, as the reference workflow does; a program's SHA-256 Proctor reads from the file itself;
- takes each repository driver's `program`, `sha256` and `operations` from the base commit's `proctor.yaml`, and reads its program from `--driver-programs DIR` (default: the checkout), except a driver whose source changes only the protocol module's version, to this release's, which it reads from `--upgrade-programs DIR` ([Protocol versions](repository-drivers.md#protocol-versions)); see [Repository drivers](repository-drivers.md);
- refuses a repository driver that isn't pinned for the job's platform or that the commit tracks;
- refuses a stub, wsstub, grpcstub, oidcstub or mailstub driver whose policy doesn't name the file its sim serves (exit 4, SIM-01; [The file a sim serves](../reference/drivers.md#the-file-a-sim-serves)), and an http, mcp, browser or ws driver with `sim_target: true` (exit 4, SIM-02);
- with a cli driver, refuses a binding that gives it no `wrapper` (exit 3, MODE-06), and starts no cli command while the tested commit makes a protected change or changes a file a command names, until `--approved-head` names the tested head (exit 4, INT-23); see [A cli suite](#a-cli-suite);
- with `--earlier-reports DIR`, says which earlier attempts of the same workflow run failed a scenario for the same commit and inputs (see [Re-runs](#re-runs)).

In the reference workflow, what the pull request can change and what comes from the base commit:

```mermaid
flowchart TB
  subgraph tested["Tested commit: the pull request's test merge"]
    code["application source"]
    specs["proctor/: specifications, proctor.yaml, approved files"]
  end
  subgraph base["Base commit"]
    env["proctor/verify/: the environment"]
    drvsrc["proctor/drivers/: repository driver source"]
    pins["proctor.yaml: driver pins and operations"]
  end
  release["pinned Proctor release, checked by SHA-256"]
  code -->|"build job"| image["image"]
  image -->|"verify job: compose up"| app["running application"]
  env --> app
  drvsrc -->|"built outside the checkout"| programs["driver programs"]
  specs --> proctor["proctor run --authoritative"]
  pins --> proctor
  programs --> proctor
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

The reference workflow ([`examples/github/proctor.yml`](../../examples/github/proctor.yml)) builds the image in one job and verifies it in another, with a pinned Proctor release whose signed provenance and checksums it checks. A third job, `verdict`, is the required check: it fails if any prerequisite failed or was skipped.

Copy `examples/github/` as its README says, and pin `PROCTOR_VERSION` and `PROCTOR_SHA256` to a release, which the workflow installs with the `setup-proctor` action (see [In CI](install.md#in-ci)). The workflow handles `merge_group` too. It starts the disposable environment from `proctor/verify/` on the base commit, never the pull request's, so merge an environment change before the change that needs it. Its binding marks the environment `disposable: true`.

## First pull request

Authoritative mode takes some inputs from the base commit, never from the tested one, so the pull request that adds them can't pass on them. Before `verdict` can pass, the target branch must already hold:

- a CODEOWNERS file (`.github/CODEOWNERS`, `CODEOWNERS` or `docs/CODEOWNERS`). Proctor asks GitHub for its errors at the base, and with none there it exits 4 (INT-11), saying so; `protected_owners` is checked against the base's file too;
- each repository driver: its `program`, `sha256` and `operations` in the base's `proctor.yaml` and, for the reference workflow, its source under `proctor/drivers/`, which the workflow builds. A driver the base doesn't have isn't started, and every scenario that uses it is NOT_RUN `driver_not_in_base` (exit 2);
- for the reference workflow, `proctor/verify/`, the environment it starts; without `proctor/verify/compose.verify.yaml` on the base, the verify job fails.

The workflow file can come in the same pull request, but the report then says `trust.workflow_changed: true`, and the job summary that the result isn't authoritative until that change is approved.

So adopt authoritative mode in two steps. First merge a pull request that adds CODEOWNERS, `proctor/verify/` and any repository drivers, before `verdict` is a required check: its own `verdict` fails with INT-11, so it merges on a code owner's review alone. Then require `verdict`; from the next pull request on, it can pass.

Without `protected_owners` in `proctor.yaml`, the run prints one `UNOWNED` line with the number of protected files, since it has no owners to check CODEOWNERS against; set it to list each protected file whose CODEOWNERS rule names none of them (OD-16).

## A cli suite

A suite whose cli commands run the project's own program, with no application image or Compose, uses the reference workflow's three jobs and an `approval` job; [`examples/github/proctor-cli.yml`](../../examples/github/proctor-cli.yml) is the workflow:

- **approval**, with only `pull-requests: read` and no checkout, asks GitHub for the pull request's `reviewDecision` and head, and outputs `approved: true` only when the decision is `APPROVED` for the head this run tests. That counts as a code owner's approval only with the branch protection below: code-owner review required, stale approvals dismissed and approval of the latest push required. A merge group counts as approved, since only pull requests that met those rules can join one. The workflow also runs on `pull_request_review`, so an approval or a dismissal starts it again.
- **build** builds the tested program from the tested commit, in a job of its own with only `contents: read`, and outputs its SHA-256.
- **verify** checks the downloaded program against that SHA-256, puts its folder on `PATH`, so the cli commands' `program` resolves to it, pulls the image the commands run in, pinned by digest, and gives the binding the release's [`proctor-sandbox`](../reference/drivers.md#proctor-sandbox) as the wrapper, which runs whatever it is given only in a container: no network, a read-only root, every capability dropped, `no-new-privileges`, the runner's user, the checkout mounted read-only at its own path, the program's folder mounted read-only at its own path, one scratch folder writable (`$RUNNER_TEMP/work`, which is also Proctor's `TMPDIR`, so a command that reads back what another wrote finds it), and none of the job's variables. The binding names it, `drivers: { cli: { wrapper: [<dist>/proctor-sandbox, --image, <image>@sha256:<digest>, --ro, <checkout>, --ro, <program's folder>, --rw, <scratch folder>, --] } }` under the cli driver's name in `proctor.yaml`, so every command runs through it ([CLI checks](../reference/drivers.md#cli-checks)), and names the program as the run's subject, `programs: { mytool: { path: <the downloaded file>, built_sha256: <the build's SHA-256> } }`; Proctor reads the file's SHA-256 before anything runs and refuses a mismatch (REP-11). A program that runs from an image built in the build job gives the image's digests as `image` instead. Proctor, a pinned release, runs on the host, with `--received` outside the scratch folder, and with `--approved-head`, the pull request head or, for a merge group, the tested commit, when `approval` said so.
- **verdict** is the reference workflow's: the required check, which accepts only a passing authoritative report for this commit and attempt.

The wrapper is what keeps the tested commit off the job's host. The driver passes it each command's program as the path it resolved, then the arguments, so the container must see every program at the same path: the checkout's files through its mount, the tested program through its folder's, and a system program such as `sh` in the image. It starts in the command's folder, which must be inside a mounted one, with only the command's variables, `PATH`, `HOME` and `TMPDIR`; pass on with `--env NAME` any variable a command lists in `env` that the container needs. With `proctor-sandbox` from the same release as `proctor`, the report says `proof sandbox: proven` and what the container takes away; the example's `verdict` requires it, so a binding that loses the sandbox fails the check. Any other wrapper is `sandbox: unproven`, and then the job alone vouches for what it isolates:

- **No command runs on the job's host.** Authoritative mode reads `proctor.yaml` and the specifications from the tested commit, so a pull request can change a command to anything, such as `sh -c …`. Proctor refuses a binding without a wrapper for each cli driver (MODE-06). Through the wrapper that runs in the container too, which sees only the read-only checkout, the program's folder and the scratch folder; on the host it could read the job's tokens from the environment of Proctor or the runner, which the same user can read under `/proc`, reach the network, and rewrite the verifier, the binding or the report. Proctor refuses a wrapper inside the checkout (MODE-01), checks its SHA-256 before every run, and names it with that SHA-256 in the report's `proof wrapper`.
- **Nothing the pull request changed runs before a code owner approves it.** The container is only as strong as Docker's isolation, so Proctor doesn't rely on it alone: while the tested commit makes any protected change, or changes a repository file that a cli command's `program` or fixed `args` name, protected or not, an authoritative run starts no cli command and exits 4 (INT-23), listing each such file as `CLI FILE CHANGED`. So every command that starts, with the scripts under the protected folder, the specifications that choose its arguments and every file it names, is either the base's, reviewed when it merged, or one a code owner approved. Once a code owner approves, the run with `--approved-head` runs the tested commit's commands, and its report says `trust.cli_commands: approved`. Proctor can't check the approval itself, so `approval` must; an `--approved-head` naming any other commit than the tested head is refused (INT-23). What a command runs or reads without naming it, such as the application's source that `go run ./cmd/mytool` builds, isn't covered, which is what the wrapper is for. Authoritative mode never runs the tested commit's environment scripts, and the binding's `programs` are only hashed.
- **The verify job holds nothing worth taking.** It needs only `contents: read` and `id-token: write`, and no cloud role or other service may trust this workflow's OIDC tokens, since code in the job can request one for any audience. Keep it so even with the wrapper, since a mistake in the wrapper puts the commands back on the host.
- **A command doesn't outlive its deadline.** At the deadline the driver sends SIGTERM and then SIGKILL to the wrapper's process group; `docker run` passes SIGTERM on to the container, but a container whose `docker run` was killed keeps running. `proctor-sandbox` removes it within a second or two then, so nothing a command started runs on; a wrapper of your own must do the same.

A command with `network: none` also runs the wrapper without network, which `docker` doesn't need, since it reaches Docker through its socket. On Ubuntu 24.04, AppArmor may refuse the unprivileged user namespaces that need, and the run then stops with CLI-06; `sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0` in a step before Proctor allows them for the rest of the job.

To check what the program wrote, read the scratch folder with the [fs driver](../reference/drivers.md#file-checks), which runs on the host but reads only inside its roots and never follows a link the program left there, rather than with a cli command that runs a shell reader, which runs on the host too and follows any link it doesn't check for.

A suite with a cli driver beside an application image needs the same wrapper and `approval` job in [`examples/github/proctor.yml`](../../examples/github/proctor.yml), which has neither, since its suite has no cli driver.

The container's start counts in each step's `$.duration_ms`; see [CLI checks](../reference/drivers.md#cli-checks). Proctor's own self-check ([`.github/workflows/proctor.yml`](../../.github/workflows/proctor.yml)) uses a verifier built from the base commit instead of a release, since the program it tests is Proctor, and the owner's `review-override` label as the approval.

## Deciding approval in the verdict

The reference workflows leave approval to GitHub: code-owner review of the protected files is required, so `verdict` reads only whether the report passed. A verdict that decides for itself whether a pull request needs approval, such as one that lets a label stand in for a review, must not take that from the report's `trust.approval_required`: the report is written on the verify job's host, which code a [wrapper](#a-cli-suite) failed to contain could reach, so the report can say `false`. Compute it in a job that runs nothing from the pull request, from the commits alone, with a pinned Proctor or one built from the base commit (`TESTED` is `github.sha`, the test merge):

```sh
proctor diff --head "$TESTED" --pr-head "$PR_HEAD" --json | jq -e '.protected_changes == 0'
```

`proctor diff` reads only Git objects, starts no driver and runs nothing from the commits. Check out with `persist-credentials: false` and `fetch-depth: 2`, so the test merge's parents are there, and give a merge group `--base "$BASE"` instead of `--pr-head`. GitHub's list of the pull request's changed files is another source, if the verdict matches it against the protected folder and `protected_paths` as Proctor does. Proctor's own workflow counts the changes so in its `approval` job, decides the approval there from the owner's label, and fails `verdict` when the report's `summary.protected_changes` differs from that count.

The verdict still takes the report's `result` as the run's: with every cli command in the wrapper's container and INT-23 keeping unapproved changes from starting any, only code a code owner reviewed runs on the verify job's host, apart from what a command runs without naming it, and a forged report would need code that escaped the container. That is what the verdict trusts, with the checks Proctor made before the run.

## Rehearsing a run

`proctor run --authoritative --rehearse` runs an authoritative run on your machine, so a failure only this mode finds, such as CLI-04 on the tested commit, a refused binding or subject (MODE-01, MODE-06, REP-11), a change that needs `--approved-head` (INT-23), a stub without its route file (SIM-01), a repository driver the base doesn't have, or a protected change, shows before the first pull request does:

```sh
proctor run --authoritative --rehearse --binding /tmp/binding.yaml --base main --report /tmp/report.json
```

It takes the flags the workflow passes, `--env-file`, `--driver-programs` and `--earlier-reports` included, runs every check above and then the scenarios, and skips only what GitHub alone can answer: the job's OIDC identity (MODE-03), with it whether the workflow changed (MODE-04), and GitHub's CODEOWNERS check (INT-11). OD-16 still reads the base's CODEOWNERS file. A rehearsal is never authoritative:

- its header and `RESULT` line say `rehearsal, non-authoritative`, and it lists each skipped check as `SKIPPED`;
- its report has `mode: rehearsal`, `trust.reason`, the skipped checks in `trust.skipped`, and `skipped` for `trust.workflow_identity` and `trust.workflow_changed`, so a verdict that accepts only `mode: authoritative` with a verified identity, as the reference ones do, refuses it, and `--earlier-reports` ignores it;
- it writes no job summary, and is refused when `CI` or `GITHUB_ACTIONS` is set (exit 3), so a CI job can't run it in place of the authoritative run.

Its exit codes are an authoritative run's.

## Re-runs

Anyone with write access can re-run a failed job, and a passing re-run replaces the failure in the merge check. Proctor doesn't block that, but it makes it visible. The reference workflow uploads each attempt's report as the artifact `proctor-report-<attempt>`, and on a re-run downloads the earlier ones into a folder outside the checkout and passes it with `--earlier-reports`. Proctor then lists, in the report's `earlier_attempts`, on the terminal and in the job summary:

- each earlier attempt that recorded a scenario FAIL for the same run, tested commit and input hashes, with the failing scenario IDs (an ERROR or an integrity violation doesn't count);
- each earlier attempt without such a report, as `unknown`, never as clean;
- each file in the folder it ignored, with the reason: another run, commit or input hashes, a later attempt, a symbolic link or anything but a regular file, more than 64 MiB, or not an authoritative report.

The result and exit code don't change. Proctor needs no token or API call for this. A folder inside the checkout, or the flag in local mode, exits 3.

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

The kind is only a claim, so it can add a failure and never removes one: `feature` keeps today's rules. `proctor diff` exits 4 on a mismatch and lists each one with its place; `proctor run --authoritative` reports each as a `CHG-02` integrity violation and runs nothing. An unknown kind exits 3. In the reference workflow ([`examples/github/proctor.yml`](../../examples/github/proctor.yml)) the label `proctor:refactor`, `proctor:docs`, `proctor:fix` or `proctor:feature`, in any letter case, sets the kind; two `proctor:` labels, or one naming no kind, fail the first job before anything is built. The report's `change_kind` and the job summary record the kind and where it came from (`--change-kind-source label`). Anyone who can label the pull request can pick the kind, and Proctor judges only the protected files, not the application code.

## The OIDC token

- The OIDC token must have audience `proctor` and be signed with RS256 by a key of at least 2048 bits, with 60 s of clock skew allowed; a missing token, one that doesn't verify, and one naming another commit, repository, run or attempt exit 4 (MODE-03).
