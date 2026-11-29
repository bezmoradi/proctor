# Development

To build from source, with Go 1.27.4 or later: in Proctor's checkout, `scripts/build.sh <dir>` builds `proctor`, its drivers and the simulators into `<dir>` (`bin/` by default), and `--install` also copies them into `$(go env GOPATH)/bin`. `scripts/release.sh <version> <dir>` builds a release folder from a clean checkout: the four archives, the notices, `install.sh` and `SHA256SUMS`.

```sh
go build ./... && go vet ./... && test -z "$(gofmt -l .)"
sh scripts/check-arch.sh
scripts/build.sh /tmp/proctor-bin && /tmp/proctor-bin/proctor version --features
```

CI (`.github/workflows/ci.yml`) runs these and the rest of the checks in [CLAUDE.md](../CLAUDE.md#verify) on every pull request. A pull request needs a linked issue (`Closes #<n>`) to merge. This repository doesn't include Proctor's test suite.

## Self-check

The root `proctor/` folder is Proctor's check of itself with the cli driver: its scenarios run the `proctor` first on `PATH`: `version` and `--features`, `validate` on the sample, `run` without `--binding`, `init`'s refusals, and what each feature added since must do. For those, the scenarios run Proctor against small projects of their own under `proctor/environments/selfcheck/`, which INT-05 doesn't scan: one with a file the manifest doesn't list (`validate` and `integrity` exit 4), two whose `requires` aren't met (exit 3), one with invalid invariants, `unless_passed` outside cleanup, a `save` capture with two groups and `consistently` in cleanup (exit 3), and `run/`, whose cli commands use only `sh` and a file in `TMPDIR` named after the cli driver's process, so two self-checks at once don't share it. A full run of `run/` checks `unless_passed`, `left_state_behind` and `dirty_since` in its JSON report; `--only` and `--rerun-failed` against its saved `report.json` check a partial run; `report failed` and `report show` read that report; and two refusals check that authoritative mode takes no selection and needs `--report`. `specs/commands.yaml` runs `run --authoritative --json` on the committed `run/` fixture with the bindings in `commands-auth/`, which sit inside the checkout. With no OIDC token and no `GITHUB_TOKEN`, which the cli driver never passes, it must exit 4 with MODE-03, INT-11, REP-11, MODE-01, CHG-01, REP-10 and INT-09, with no driver started and no scenario run, so the pull request's own build proves its authoritative refusals. The rest of it checks the local refusals of `run`, `approve` and `logs normalize`, exit 2 from `commands-not-ready/` and `commands-broken/` (a missing repository driver program), and exit 3 before anything starts for a `--report` path that is a symbolic link (`/dev/stdout`) on `commands-paths/`, and the JSON of `validate`, `integrity`, `report` and `version`. `instances/` runs on three [instances](guides/parallel-instances.md), named from its `environment.name`, whose `up` scripts empty their own folder and write a file in `TMPDIR` named after the instance, which its cli command, built from `${instance.name}`, reads back; its JSON report must show a group kept on one instance, files placed first and last on each, every `up` and `down` passing, and one summary. A relation and a command only `c.yaml` uses check that the instances run the whole-suite checks once, not on each share, and a second run with `--timings` on its `timings.json`, where one scenario sits under another file, must share the files out by those durations. `cleanups/` checks a cleanup `retry` and `expect_one_of`, `invalid-instances/` the refusals ENV-01 (missing scripts and a malformed `name`), ENV-03, ENV-04, EXE-15 and EXE-16, and the root suite's own `run --instances 2` must be refused, since it declares no `environment`. `specs/validation.yaml` runs `validate --json` on the `validation-*` fixtures, each holding several deliberate faults of one theme, and asserts every finding's rule, message and count, so a rule that stops refusing, or starts refusing valid input, fails it; it also checks that `run`, with `--binding` and with `--instances`, refuses an invalid suite and runs none of it. The `drivers-*` fixtures declare every official driver and check each driver's refusals and step descriptions; `drivers-cli-located/` checks CLI-04 at `run`, and `drivers-judged/` starts `proctor-sim-otel` and `proctor-sim-http` from its `up` script, found next to the `proctor` that runs it, to check secret, overflow and redaction judgments. `specs/followup.yaml` checks that a local `run` and `mutate` refuse an unlisted specification (INT-05) and a `--report` path they couldn't write before anything starts (`followup-unlisted/`), that `run --json` prints its refusals, that `mutate` takes a `time_limits.max_call` under 10 s as its default `--call-timeout` (`followup-mutate/`), that a cli answer with 1 MiB of `<` on stdout and stderr fits one protocol message (`followup-cli/`), and that INT-22 names the configuration file it read (`followup-requires/`, `followup-requires-used/`). `specs/judging.yaml`, `specs/runstate.yaml` and `specs/diffmut.yaml` make each matcher, timing mode, setup and cleanup outcome, secret scrub, app-log and transcript comparison, invariant state, `proctor diff` kind and mutation verdict fail at least once, with fixtures named after each file. SELF-008 runs `integrity --commit HEAD`, so it passes only once the fixtures are committed. CI's "Sample end to end" job runs it in local mode in the step "Proctor checks itself". To run it locally, from the repository root:

```sh
scripts/build.sh /tmp/proctor-self
export PATH="/tmp/proctor-self:$PATH" PROCTOR_NO_UPDATE_CHECK=1
(cd examples/sample/proctor/drivers/kafka && GOWORK=off GOTOOLCHAIN=go1.27.4 CGO_ENABLED=0 GOFLAGS=-mod=readonly \
  go build -trimpath -buildvcs=false -o bin/proctor-driver-kafka ./cmd/proctor-driver-kafka)
proctor validate
proctor run --binding proctor/environments/local.yaml
```

The third line builds the sample's `kafka` driver, as step 1 of [`examples/sample/README.md`](../examples/sample/README.md) does, since SELF-003 validates the sample's configuration; the sample's stack needn't run. The binding passes `PROCTOR_NO_UPDATE_CHECK` to the checked commands, so it must be set. `proctor.yaml` protects `examples/sample/proctor/` because SELF-003 names a file there, and an observe command's files must be protected (CLI-04).

On a pull request and in a merge queue, `.github/workflows/proctor.yml` also runs it in [authoritative mode](guides/ci-github.md), modeled on the reference workflow, [`examples/github/proctor.yml`](../examples/github/proctor.yml):

- **build** builds the pull request's `proctor`, its drivers and the sample's `kafka` driver into an image, with only `contents: read`.
- **verify** builds the verifier, `proctor` and its drivers, from the base commit's source with its `scripts/build.sh`, outside the checkout; no release is pinned. On `PATH` it puts a `proctor` script, outside the checkout, that runs the pull request's image with no network, no environment but `PROCTOR_NO_UPDATE_CHECK`, and the checkout mounted read-only, so this job's host never runs the pull request's code. The binding gives that image's ID as both digests.
- **verdict** is the check to require: it fails unless the report is a passing authoritative report for this commit, run and attempt. The owner adds it to the ruleset on GitHub; `.github/rulesets/main.json` lists it.

The scenarios are the tested commit's. A change to a protected file, in `proctor/`, `examples/sample/proctor/` or `.github/`, is listed as "approval required", with any weakening, in the report and the verify job's summary. There is no code-owner rule: `verdict` fails on such a change until the owner adds the `review-override` label after the latest push, as the Workflow guard does; adding or removing the label runs the workflow again. A merge group run skips this, since each pull request in it passed `verdict` first. The workflow runs as the pull request has it, so the Workflow guard check needs the owner's `review-override` label for a change to it.

## Releasing

Only the owner (bezmoradi) can release: `.github/workflows/release.yml` refuses a tag pushed by anyone else, one not on main, and one that isn't `vMAJOR.MINOR.PATCH` or `vMAJOR.MINOR.PATCH-PRERELEASE`. A prerelease tag makes a prerelease, which `latest` and the update check skip.

1. Set the new version: nothing to bump, the tag is the version.
2. Tag main and push the tag:

   ```sh
   git fetch origin && git tag -a vX.Y.Z -m "proctor X.Y.Z" origin/main && git push origin vX.Y.Z
   ```

3. Watch the release workflow: `gh run watch "$(gh run list --workflow release.yml --limit 1 --json databaseId --jq '.[0].databaseId')"`. It builds with `scripts/release.sh`, checks the archives and `install.sh`, signs their provenance and drafts the release.
4. Check the draft: `gh release view vX.Y.Z` lists the four archives, the notices file, `install.sh` and `SHA256SUMS`.
5. Publish it: `gh release edit vX.Y.Z --draft=false`, or on the releases page. From then on the one-command install installs it and older versions announce it.
