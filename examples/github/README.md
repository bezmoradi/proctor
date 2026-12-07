# Reference GitHub configuration

This folder is laid out as the root of a repository that Proctor checks in CI:

| Path | What it is | Copy it to |
|---|---|---|
| `proctor.yml` | The reference workflow, for an application image, with its `verdict` job as the required check | `.github/workflows/proctor.yml` |
| `proctor-cli.yml` | The workflow for a suite whose cli commands run the project's own program, with no application image | `.github/workflows/proctor.yml`, instead of `proctor.yml` |
| `cli-env/` | The `up` and `down` scripts for `proctor-cli.yml`: `up` writes the binding from the values the workflow passes with `--environment-var`, and a local binding without them | `proctor/env/`, as the scripts `environment` names, instead of `proctor/env/` above |
| `CODEOWNERS` | The code owners of the protected files | `.github/CODEOWNERS` |
| `proctor/env/`, `proctor/environments/` | The disposable environment: the `up` and `down` scripts, which authoritative mode runs from the base commit, and the Compose file they start, with the application, PostgreSQL and a stand-in identity provider, each pinned by digest | `proctor/env/`, `proctor/environments/` |
| `proctor/proctor.yaml`, `proctor/manifest.yaml`, `proctor/specs/` | The specifications of the small application below | your own, with `environment`, `protected_owners` and `identity_check` as here |
| `Dockerfile`, `app.py` | A small notes API written with Python's standard library, which checks each bearer token with the identity provider and keeps notes in memory | nothing: it stands in for your application |

Proctor's CI runs the workflow's steps against this folder on every pull request ([What Proctor's CI runs](#what-proctors-ci-runs)), so a change that breaks the workflow, the environment or the verdict fails there.

To use them:

1. Copy the files as the table says, and add `environment: { up: env/up.sh, down: env/down.sh }` and `protected_owners` to `proctor/proctor.yaml` ([Start the environment from Proctor](../../docs/guides/environments.md#start-the-environment-from-proctor)).
2. Replace the owners, in `CODEOWNERS` and `protected_owners`, and add a line with an owner for each `protected_paths` entry of `proctor/proctor.yaml`, such as `/db/migrations/ @your-org/verification-owners`: an authoritative run refuses a change to a protected file that no rule gives an owner, since GitHub would merge it without a code owner's review (INT-25). Set `PROCTOR_VERSION` to a release of the series `requires.proctor` names, `PROCTOR_SHA256` to the line for `proctor-<version>-linux-amd64.tar.gz` in that release's `SHA256SUMS`, and `<commit>` in `bezmoradi/proctor/actions/setup-proctor@<commit>` to a commit of Proctor's repository (see [In CI](../../docs/guides/install.md#in-ci)).
3. Set `identities` in `proctor/env/up.sh` to the `bearer` identities `proctor/proctor.yaml` declares, and adapt `proctor/environments/compose.verify.yaml` to the application: its dependencies, port 8080 and its issuer setting. Pin every image there by digest. The same scripts start the environment on your machine: `proctor run` builds the image from the checkout when nothing passes one ([A pair of scripts for your machine and CI](../../docs/guides/environments.md#a-pair-of-scripts-for-your-machine-and-ci)).
4. Rehearse the run on your machine with the flags the workflow passes ([Rehearsing a run](../../docs/guides/ci-github.md#rehearsing-a-run)).
5. Merge these files in a first pull request, before `verdict` is a required check: authoritative mode reads CODEOWNERS, the environment and any repository drivers from the base commit, so that pull request's own `verdict` fails (INT-11) and it merges on a code owner's review alone ([First pull request](../../docs/guides/ci-github.md#first-pull-request)).
6. Then protect the target branch with the settings below, which make `verdict` required; from the next pull request on, it can pass.

For `proctor-cli.yml`, set `TOOL` to the name the commands' `program` gives and `TOOL_IMAGE` to an image pinned by digest that the program runs in, replace its build step with yours, and give `proctor.yaml` `environment: { up: env/up.sh, down: env/down.sh }` with the scripts from `cli-env/`, merged before the workflow, since authoritative mode runs the base commit's; [A cli suite](../../docs/guides/ci-github.md#a-cli-suite) says what it isolates and why, and why its `approval` job asks GitHub for the pull request's review decision before the cli commands may run a change.

To run this folder from Proctor's checkout, with a `proctor` built from it first on `PATH`:

```sh
docker build -t github-example:dev examples/github
APP_IMAGE=github-example:dev proctor run -c examples/github/proctor/proctor.yaml
```

## What the workflow does

- **build** builds the application image from the tested commit and outputs its digest. It's the only job that runs the pull request's code on its host, and it has only `contents: read`.
- **verify** (`contents: read`, `id-token: write`):
  - installs the pinned release first, with the [`setup-proctor` action](../../docs/guides/install.md#in-ci): the action checks the signed provenance of the archive and of the release's `SHA256SUMS`, the archive against the pin and `SHA256SUMS`, its files against its own `SHA256SUMS` and `proctor version`, extracts it under `$RUNNER_TEMP` (outside the checkout), and logs the SHA-256 of the `proctor` it installed. Its drivers sit beside it, as INT-17 requires.
  - loads the image and checks its ID against the build's digest.
  - runs Proctor with `--github-event`, which takes the pull request head or the merge group's base from the event, and uploads the report, also when Proctor failed. The base the event names is the one whose environment Proctor starts. Proctor takes `proctor/` **from the base commit**'s Git objects into a folder outside the checkout, refusing anything there that isn't a regular file (INT-13), and runs that copy's `env/up.sh`, never the pull request's, so an unapproved change to the environment, such as a privileged container or a host mount, never runs on this host with this job's token; it takes effect once it's merged. A change that fixes a broken environment on the base can't pass so, and needs an approval job and `--approved-head` ([When the base's environment is broken](../../docs/guides/ci-github.md#when-the-bases-environment-is-broken)). The script gets only `PATH`, `HOME`, `TMPDIR`, `USER`, `LOGNAME`, `LANG`, `LC_ALL`, Proctor's instance variables and the two values the workflow passes with `--environment-var`, the image to start and the digest the build job gave it, so no variable of the job, such as the OIDC request token, reaches it or a container ([The environment from the base commit](../../docs/guides/ci-github.md#the-environment-from-the-base-commit)). Each repository driver comes from the base commit too: Proctor copies its folder, `proctor/drivers/<name>/`, from the base's Git objects and runs the base entry's `command` in the image the base pins by digest, with that copy mounted read-only, so the pull request's driver code never runs here ([In authoritative mode](../../docs/guides/repository-drivers.md#in-authoritative-mode)). A driver change, a new driver included, takes effect once it's merged, so merge it before the specifications that need it. A private driver image needs a `docker login` step before the run.
  - `up.sh` refuses to build anything when the workflow passes no image, starts `environments/compose.verify.yaml` with `docker compose up --wait`, checks that the image's ID is the build's digest, reads the image the running app container runs, asks the environment's identity provider for each identity's token, writes it to `PROCTOR_ENV_FILE`, and writes the binding (mode 0600, outside the checkout), which names the tokens' variables, never the tokens and gives both image digests (REP-11). Proctor runs the scenarios against it, then the base's `env/down.sh`, which takes the Compose project down, also when the run fails.
- **verdict** is the required check. It runs with `if: always()` and no permissions, downloads this attempt's report, installs the release as `verify` does, and runs [`proctor report verdict`](../../docs/guides/ci-github.md#the-verdict) with `--github`, `--needs` and `--proctor-version`: it fails when any job didn't succeed, or when the report is missing or isn't a passing authoritative report of this release for this commit, run and attempt with a verified workflow identity (REP-13, MODE-03). A pull request from a fork gets no OIDC token, so Proctor refuses it (exit 4, MODE-03) and the verdict fails.

A merge queue needs `merge_group` in the workflow and the `verdict` check required in the branch protection or ruleset.

Because the environment comes from the base, `environment` in `proctor/proctor.yaml` and its scripts must be on the target branch before `verdict` is required: a pull request whose base has no `environment` fails (exit 3, ENV-07). An application change that needs a new environment fails until the environment change merges, so merge the environment change first in its own pull request, and keep it working with the application version already on the base.

## Adapting it

### An application that controls the runner's Docker

The workflow's trust rests on the pull request's code never running as root on the verify job's host. An application that mounts the host's Docker socket, for example to start a container per session, breaks that: whoever controls the Docker daemon is root on the runner. The pull request's application code, built into the image, can then read the job's tokens, the OIDC request token included, from the runner's processes, replace the verified `proctor` under `$RUNNER_TEMP`, or rewrite the report, so a hostile pull request can make `verdict` pass. Taking the environment from the base doesn't help, because the base's environment itself hands the socket to code from the pull request.

Proctor can't make that host trustworthy, and its report can't tell. Keep the socket away from the job's host: start the environment inside a virtual machine on the runner, or on another machine the job reaches over the network, and run Proctor, its report and `verdict` outside it, with no token of the job inside. The docker driver then reads that machine's daemon. Until then, treat the result as non-authoritative.

## Branch protection

```json
{
  "required_status_checks": { "strict": true, "checks": [{ "context": "verdict", "app_id": 15368 }] },
  "enforce_admins": true,
  "required_pull_request_reviews": {
    "dismiss_stale_reviews": true,
    "require_code_owner_reviews": true,
    "required_approving_review_count": 1,
    "require_last_push_approval": true
  },
  "restrictions": null,
  "allow_force_pushes": false,
  "allow_deletions": false
}
```

Apply it with `gh api -X PUT repos/<owner>/<repo>/branches/main/protection --input <file>`. App ID 15368 is GitHub Actions, so a status posted with a person's token can't satisfy the check.

**`required_approving_review_count` must be at least 1.** With 0, GitHub doesn't enforce "Require review from Code Owners": in the test below, a pull request that skipped verification and one that dropped an assertion both became mergeable. With 1, every pull request needs an approval, including the ones that change no protected file.

Branch protection and rulesets on a private repository need a paid plan. On GitHub Free, the API refused both with "Upgrade to GitHub Pro or make this repository public".

## What GitHub enforces

A test on 2026-11-14, in a temporary public repository with the settings above, showed how GitHub treats the workflow's jobs and the `verdict` check. It ran an earlier form of the workflow, so it shows GitHub's side only; what Proctor checks is in [Authoritative mode](../../docs/guides/ci-github.md).

| Pull request | Checks | Merge state |
|---|---|---|
| Changes documentation only | build, verify and verdict pass | `BLOCKED` until it is approved |
| Gets a `verdict` status posted with a personal token on a failing head | the status succeeds, the check run fails | `BLOCKED`: the required check is pinned to GitHub Actions |
| Breaks the build | build fails, verify is skipped, verdict fails | `BLOCKED` |
| Adds `if: false` to the verify job | verify is skipped, verdict fails | `BLOCKED` |
| Also makes the verdict always succeed | verdict passes | `BLOCKED` until a code owner approves the workflow change; mergeable with 0 required approvals |
| Drops an assertion from a specification | all pass | `BLOCKED` until a code owner approves; mergeable with 0 required approvals |
| Falls behind after another pull request merges | – | `BEHIND`, since the check requires an up-to-date branch |
| Adds, in an earlier commit, a workflow that posts a passing `verdict`, and removes it in the last | at the first commit a fake `verdict` passes beside the real one, which fails | `BLOCKED` at both commits: both check runs come from GitHub Actions, and a failing one with the same name still blocks |

Not shown by it: an approval by a second account turning `BLOCKED` into mergeable, and a new push dismissing that approval; a ruleset-required workflow, which needs GitHub Enterprise Cloud; merge queues and `merge_group` runs; and pull requests from forks.

## What Proctor's CI runs

The `reference-build`, `reference-verify` and `reference-verdict` jobs of [Proctor's CI](../../.github/workflows/ci.yml) run this folder on every pull request, and its `workflows` job lints both workflow files:

- `reference-build` runs the workflow's build step in this folder and uploads the image.
- `reference-verify`, with only `contents: read`, downloads the image, checks its ID as the workflow does, and runs `proctor validate` and `proctor run` on `proctor/` in local mode, with `APP_IMAGE` and `APP_BUILT_DIGEST` set as the workflow passes them.
- `reference-verdict` runs with `if: always()`, downloads this attempt's report and runs `proctor report verdict` with `--github` and `--needs`, as the workflow's verdict job does, in local mode.
- `workflows` runs actionlint and zizmor on `proctor.yml` and `proctor-cli.yml`, with a commit in place of `<commit>`.

So the build step, the image's ID checks, the pinned images, the environment scripts, the tokens from the identity provider, the binding, the artifacts passed between jobs and the verdict's `--needs` check all run for real. These don't, since only a pull request in a repository configured as above can run them:

- the `setup-proctor` action with a release pin: the jobs build Proctor from the pull request instead, so the example always runs with the code beside it;
- the authoritative run: the job's OIDC identity (MODE-03), whether the workflow changed (MODE-04), `--github-event`, GitHub's CODEOWNERS check (INT-11) and the environment taken from the base commit (which a [rehearsal](../../docs/guides/ci-github.md#rehearsing-a-run) on your machine checks); so the verdict checks a local report here, not an authoritative one;
- CODEOWNERS, branch protection, reviews, labels, merge queues and forks;
- `proctor-cli.yml`, beyond the lint; Proctor's own [self-check](../../docs/development.md#self-check) runs a cli suite in authoritative mode, with a verifier built from the base commit.
