# Working on Proctor

## Requirements

`docs/` is the documentation for users and the source of truth for how Proctor behaves. Each topic has one page, listed in `docs/README.md`: how-to pages under `docs/guides/`, lookup pages under `docs/reference/`. Say each thing once, on the page that owns it, and link to it from elsewhere. `README.md` is the landing page: what Proctor is, how it works, installing and the quick start.

Every change updates, in the same piece of work:

- the `docs/` page that owns the topic, with what users need, plus `docs/reference/rules.md` for a new or changed rule ID, `docs/reference/reports.md` for a new result reason or report field, and `docs/reference/diff.md` for a new `proctor diff` kind;
- `README.md` only when what it covers changes;
- `internal/commands/features.go`, for a new feature, with the release it comes in, so `proctor version --features` lists it ([Feature releases](docs/development.md#feature-releases)).

CI's Markdown and link checks cover every tracked `.md` file, so a moved heading must take its links with it.

## Say no first

Every command, flag, configuration key and specification field is something each user must learn and every release must keep. Before adding one, show that no existing one can do the job, and name the user who needs it; without both, don't add it. Prefer removing or merging surface to adding it: two ways to do one thing is one too many.

## Quality bar

Proctor exists to catch what coding agents get wrong, so it must meet a higher standard than the code it checks. Fix every defect you find, whatever its size: a wrong word in a message, a misleading error, a check that accepts a wrong type, a docs line that disagrees with the code, a lint warning, a run that passes only sometimes. Severity decides the order you fix things in, never whether you fix them. Don't wave a problem away as trivial, cosmetic, unlikely, pre-existing or out of scope, and don't leave a TODO or a vague follow-up in its place. If something can't be fixed in the current change, tell the owner plainly what it is, where it is and how you'd fix it, so it gets its own change; never leave it unmentioned. Every check fails closed: a missing field, a wrong type, an empty string or an unexpected value is refused, never read as a pass. Before you call work done, show it with hand runs of the built binary, including the run that failed before the fix.

## Compatibility

**Proctor is never backward compatible, and that is on purpose; don't add compatibility code, even when it looks kind to users.** A release supports only itself: older releases get no fixes or support. Users aren't stranded, though: every release stays published, a project names the release series it was written for (`requires.proctor`, such as `"0.8"`), and Proctor refuses a project written for another series with a clear message instead of misreading it, so a team keeps running its old release without issues until it chooses to move.

When renaming, removing or reshaping a command, flag, configuration key, specification field, rule ID, result reason, report field, exit code or driver protocol message makes Proctor better, change it outright: no aliases, deprecation warnings, fallbacks that still accept the old form, or migration code, and `docs/` describes only the new behavior. Move everything in this repository that uses the old form, such as `proctor/`, `examples/`, the drivers and the simulators, in the same change.

One exception: on a pull request, the verifier built from the base commit reads the root `proctor/` folder (see [Self-check](docs/development.md#self-check)), so a change to what that folder may contain fails `verdict` if `proctor/` uses the new form in the same pull request. Keep `proctor/` in the form the base commit reads, and move it in a follow-up pull request. The same holds for `.github/workflows/proctor.yml`: its verify job runs the base commit's `proctor` and `proctor-sandbox`, so a change to how it calls them (a flag, a variable such as `TMPDIR`, the binding) must work with the base's programs; make it in a follow-up pull request once they are on `main`.

A change to a protocol message in `protocol/` (a field or method added, removed or renamed, or a value read differently) bumps `protocol.Version` in the same change, so a driver built on another module is refused when it starts (INT-24) instead of failing its calls, and updates [Driver protocol](docs/reference/driver-protocol.md) and the Python example driver in `examples/driver-python/`, which the sample job runs; `hello`'s `protocol` field and the refusal message `versionRefusal` in `protocol/protocol.go` never change ([Versions](docs/reference/driver-protocol.md#versions)).

## Code rules

- No comments and no lint or type suppressions, in any language, docstrings and `//nolint` included. Go keeps only `//go:build` and `//go:embed` lines; elsewhere only a script's `#!` line, `// indirect` in `go.mod` and a cgo preamble stay. A warning is fixed in the code, never moved into a linter's configuration, but for the one false alarm [Comments](docs/development.md#comments) explains. `go run ./scripts/nocomments` checks it, in the Git hook and in CI ([Comments](docs/development.md#comments)).
- No `*_test.go` files and no `testdata`. There is no test code: each change is checked by hand runs of the built binary, reported with the change.

## Verify

Run from the repository root; the search must print nothing:

```sh
go build ./... && go vet ./... && test -z "$(gofmt -l .)"
for m in protocol drivers/* simulators examples/sample; do (cd "$m" && GOWORK=off go vet ./... && GOWORK=off go build -o /dev/null ./...) || echo "FAILED $m"; done
sh scripts/check-arch.sh
for m in . protocol drivers/* simulators examples/sample; do (cd "$m" && GOWORK=off go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0 run --config "$OLDPWD/.golangci.yml" ./...) || echo "FAILED $m"; done
go run ./scripts/nocomments
find . \( -name '*_test.go' -o -name testdata \) -not -path './.git/*'
scripts/build.sh <out-dir> && <out-dir>/proctor version && <out-dir>/proctor version --features
sh scripts/check-docs.sh <out-dir>/proctor
go run ./scripts/checkrequired
git ls-files -z '*.md' | xargs -0 docker run --rm --network none -v "$PWD:/workdir:ro" -w /workdir docker.io/davidanson/markdownlint-cli2:v0.18.1@sha256:173cb697a255a8a985f2c6a83b4f7a8b3c98f4fb382c71c45f1c52e4d4fed63a
git ls-files -z '*.py' | xargs -0 docker run --rm --network none -v "$PWD:/mnt:ro" -w /mnt ghcr.io/astral-sh/ruff:0.14.10@sha256:4fa40e7ecb76ed74dc4e6715dc38cd14609a990f0dbbe9ba0b6d1385006a5c81 check --isolated --no-cache --select F
PATH="<out-dir>:$PATH" PROCTOR_NO_UPDATE_CHECK=1 sh -c 'proctor validate && proctor run'
```

The Markdown line runs CI's pinned markdownlint image, and the Python line CI's pinned ruff image with only its pyflakes rules (`F`: a name defined again before anything uses it, an undefined name, an unused import), so both need Docker. `sh scripts/check-arch.sh` and the golangci-lint line fetch pinned tools with `go run`, so they need the Go module proxy and fail under `GOPROXY=off`. `.go-arch-lint.yml` lists which internal packages and third-party modules each package of the `proctor` module may import, and `scripts/check-arch.sh` also refuses any import from `protocol`, a driver or a simulator into another `proctor/...` module, and any `os`, `os/...`, `syscall`, `net` or `net/...` import, or any other Proctor package, in `internal/model`, `internal/expr`, `internal/transcript` and `internal/strictyaml`. A new package needs a component in `.go-arch-lint.yml`, and a new import an allowed edge. When the check fails, change the code; don't widen `mayDependOn` or `canUse` in `.go-arch-lint.yml` unless the new edge is the point of the change.

`.github/workflows/ci.yml` runs these checks on every pull request, every push to main and weekly, plus cross-builds for the four release platforms, govulncheck, file, spelling, shell, Python, Markdown, link and secret checks, actionlint and zizmor on the workflows, and the sample job: it builds Proctor and runs `proctor validate` and `proctor run` in local mode on `examples/sample`, whose environment scripts start `examples/sample/compose.yaml`, then the Python example driver's project, `examples/driver-python/`, against the same app, on the host and with `--drivers-in-images` in its pinned `python` image; the environment job runs `examples/environment`, an example environment in plain shell, on one and on two instances; the drivers job runs `examples/drivers`'s three suites, which run the official drivers no example application uses against real servers, sims and a desktop session, and check the failures and refused proofs each must report; the reference jobs run `examples/github`'s workflow steps against its small application: the build job's image build, `proctor validate` and `run` in local mode with the built image, and `proctor report verdict` with `--needs`, and the workflows job also lints its two workflow files; its step "Proctor checks itself" then runs `proctor validate` and `proctor run` on the root `proctor/` folder, whose cli driver specifications run the built `proctor` first on `PATH` ([Self-check](docs/development.md#self-check)). `.github/workflows/proctor.yml` runs the same self-check in authoritative mode on pull requests and merge groups: a verifier built from the base commit runs the pull request's `proctor` only inside a container with no network and the checkout read-only, and its `verdict` job sums up the run; it also fails on a change to the protected files until the owner adds `review-override` after the last push. To merge, a pull request needs every job that runs on it to pass, since `.github/rulesets/main.json` makes each one a required check and `go run ./scripts/checkrequired`, in the Workflows job, keeps it so ([Development](docs/development.md)); a change to `main.json` is applied to the live ruleset after it merges. It also needs a linked issue and exactly one of the labels `breaking` and `not-breaking` (`pull-requests.yml`; Dependabot's need neither and count as `not-breaking`), and `release.yml` refuses a patch release that holds a pull request not labelled `not-breaking` ([Releasing](docs/development.md#releasing)). One that changes `.github/`, `actions/`, `scripts/` or a lint or scanner config at the root also needs the owner's `review-override` label, added after its last push (`workflow-guard.yml`).

`examples/sample` is a Go module of its own outside `go.work`, so the loops above and CI name it; its `proctor/` uses only official drivers. `protocol/` is Proctor's own module, shared by `proctor` and the official drivers through `go.work` and `replace`; Proctor doesn't offer it to drivers outside this repository, which implement the [Driver protocol](docs/reference/driver-protocol.md) themselves. `examples/driver-python/proctor/proctor.yaml` pins its `python` image by digest, which `proctor drivers pin -c examples/driver-python/proctor/proctor.yaml`, run outside CI, moves to what the tag names now ([Pinning](docs/guides/repository-drivers.md#pinning)).

Build into a folder under `/tmp`, not `bin/` or `~/go/bin`. `scripts/build.sh` builds the drivers' checksums into `proctor`, which refuses drivers that don't match (INT-17), so every program it builds is copied or installed together.

A built `proctor` asks `api.github.com` for the latest published release on `validate`, `diff` and a local `run` (`internal/commands/update.go`); `PROCTOR_NO_UPDATE_CHECK=1`, `CI` or `GITHUB_ACTIONS` turns that off. A release follows [Releasing](docs/development.md#releasing).

## Safety

- A coding agent may commit, push, open a pull request, fix what its checks find, add the `breaking` or `not-breaking` label and `review-override`, merge it once its checks pass, and publish a release, without asking.
- A coding agent acts through the owner's GitHub account, so GitHub can't tell its actions from the owner's: add `review-override` only after reading every protected change since the pull request's last push, and say in the pull request why each one is meant.
- Never print tokens, passwords or connection strings.
- Never touch real AWS. The dynamodb, sqs and ses drivers run against local emulators.
- The redis driver runs only against a local `redis-server` or Sentinel you started, never a shared Redis.
- The mysql, mongodb, cassandra, kafka and rabbitmq drivers run only against local servers or containers you started, never shared or production ones.
- The browser driver needs an installed Chrome or Chromium, and no CI job runs it. It starts headless Chrome with a throwaway profile in `TMPDIR`; never give `chrome_path` or `remote_url` a browser that uses your own profile.
- Check the cli driver only with throwaway repositories under `/tmp`: its commands run as you, with your files and network.
- Leave Docker containers and other processes this work didn't start alone.
- Never change another repository's files unless the owner asks for that specific change.
- Proctor's files, issues, pull requests and commit messages never name or describe the owner's other projects.
- Put throwaway repositories under `/tmp/proctor-<task>-<random>/` and delete them afterwards.
