# Working on Proctor

Proctor catches what coding agents get wrong, so it must meet a higher standard than the code it checks. These rules hold for every coding agent, whatever its model, and for every file here.

Before you change a file, read the `AGENTS.md` of each folder above it. Your tool may load none of them by itself.

| Before you | Read |
|---|---|
| change `internal/`, `cmd/` or `.go-arch-lint.yml` | [internal/AGENTS.md](internal/AGENTS.md) |
| change `protocol/`, or a message between Proctor and a driver | [protocol/AGENTS.md](protocol/AGENTS.md) |
| change a driver, or run one by hand | [drivers/AGENTS.md](drivers/AGENTS.md) |
| change `docs/`, `README.md` or a heading in any Markdown file | [docs/AGENTS.md](docs/AGENTS.md) |
| change `examples/` | [examples/AGENTS.md](examples/AGENTS.md) |
| change the root `proctor/` folder, Proctor's check of itself | [proctor/AGENTS.md](proctor/AGENTS.md) |
| change `.github/` | [.github/AGENTS.md](.github/AGENTS.md) |
| add an import to any package | [Packages](docs/architecture.md#packages) |
| repeat one check, or change a script | [Every check on your machine](docs/development.md#every-check-on-your-machine) |
| compare the speed of two commits, or look for unreached code, data races, leaks, crashes and runs that fail only sometimes | [Measuring and fuzzing](docs/development.md#measuring-and-fuzzing) |
| open or merge a pull request | [Development](docs/development.md) |
| publish a release | [Releasing](docs/development.md#releasing) |

## Say no first

Every command, flag, configuration key and specification field is something each user must learn and every release must keep. Before adding one, show that no existing one can do the job, and name the user who needs it; without both, don't add it. Prefer removing or merging surface to adding it: two ways to do one thing is one too many.

## Quality bar

- Fix every defect you find, whatever its size: a wrong word in a message, a misleading error, a docs line that disagrees with the code, a lint warning, a run that passes only sometimes. Severity decides the order, never whether. "Trivial", "unlikely", "pre-existing" and "out of scope" are no reasons to leave one.
- When something can't be fixed in the current change, tell the owner what it is, where it is and how you'd fix it, so it gets a change of its own. Never leave a TODO or a vague follow-up instead.
- Every check fails closed: a missing field, a wrong type, an empty string or an unexpected value is refused, never read as a pass.

## Compatibility

**Proctor is never backward compatible, on purpose. Don't add compatibility code, even when it looks kind to users.** A release supports only itself, and older ones get no fixes. No user is stranded: every release stays published, and Proctor refuses a project whose `requires.proctor` names another series instead of misreading it.

When renaming, removing or reshaping a command, flag, configuration key, specification field, rule ID, result reason, report field, exit code or driver protocol message makes Proctor better, change it outright: no aliases, deprecation warnings, fallbacks that accept the old form, or migration code. Move everything here that uses the old form in the same change, except what the base commit's Proctor still has to read: [proctor/](proctor/AGENTS.md) and [`proctor.yml`](.github/AGENTS.md).

## Code

- No comments and no lint or type suppressions, in any language, docstrings and `//nolint` included. Fix a warning in the code, never in a linter's configuration. [Comments](docs/development.md#comments) lists the few lines that stay and the two false alarms that are switched off.
- No `*_test.go` files and no `testdata`.
- Never copy code from someone else's project, whatever its license: no paste, no snippet from memory, no line-by-line port. Take the idea and write your own. Code of the owner's other projects may be copied.
- Add no dependency, in any language or workflow, without the owner's OK. Updates of those that are there need none.

## Every change

- Update, in the same piece of work, the page under `docs/` that owns the topic ([docs/AGENTS.md](docs/AGENTS.md) says which) and, for a new feature, `internal/commands/features.go` ([Feature releases](docs/development.md#feature-releases)).
- Run `sh scripts/verify.sh`, which needs nothing from GitHub and exits 0 only when every check ran and passed.
- Show the behavior with runs of the built binary by hand, including the run that failed before the fix, and report them with the change.
- Build into a folder under `/tmp`, not `bin/` or `~/go/bin`, and copy its programs together: `proctor` refuses drivers from another build (INT-17).
- Put a second checkout in `.worktrees/<name>` (`git worktree add .worktrees/<name> -b <branch>`), never beside the repository, and remove it with `git worktree remove` once its work is merged.
- Set `PROCTOR_NO_UPDATE_CHECK=1` when you run a built `proctor`, or `validate`, `diff` and a local `run` ask GitHub for the latest release.

## Safety

- A coding agent may commit, push, open a pull request, fix what its checks find, add the labels `breaking`, `not-breaking` and `review-override`, merge once the checks pass, and publish a release, without asking.
- It acts through the owner's GitHub account, so GitHub can't tell the two apart. Add `review-override` only after reading every protected change since the last push, and say in the pull request why each one is meant. The label is needed for a change to the files `GUARDED` in `.github/workflows/workflow-guard.yml` names, and to `proctor/` and `examples/sample/proctor/`.
- Never print tokens, passwords or connection strings.
- Never touch real AWS: whatever speaks to it runs against a local emulator.
- Leave Docker containers and other processes this work didn't start alone.
- Never change another repository's files unless the owner asks for that specific change.
- Proctor's files, issues, pull requests and commit messages never name or describe the owner's other projects.
- Put throwaway repositories under `/tmp/proctor-<task>-<random>/` and delete them afterwards.

## Where a new rule goes

List the files it can be broken in, and put it in the `AGENTS.md` of the deepest folder that holds them all, once. Here goes only what holds everywhere. A new `AGENTS.md` needs a row above.
