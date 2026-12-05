# Coding agents

A coding agent asked to make a run pass can make it pass by changing the agreement instead of the application: remove an assertion, add a waiver, move a check into setup. Proctor's gate for that is the authoritative CI run and a code owner's approval of every protected change ([Authoritative mode](ci-github.md)). This page gives the agent and the developer the same warning earlier, while the change is still on their machine, and teaches agents to use Proctor well.

Everything here is advice: none of it blocks a turn, a commit or a push, and none of it replaces the CI gate.

## The warning

```sh
proctor diff --base origin/main --working-tree --brief
```

compares the branch's merge base with the working tree, uncommitted changes and untracked files included, and prints one `PROCTOR WEAKENING:` line for each weakening, with where it is, its kind and what to do, then one line counting the weakenings and the other changes:

```text
PROCTOR WEAKENING: USR-001 create: step_moved_to_setup (2 assertion(s) lost): a verification step became setup; its expectations no longer count as evidence and a mismatch is ERROR, not FAIL. Restore it, or say why in the pull request: a code owner must approve it.
PROCTOR: 1 weakening(s), 0 changed action(s) or expectation(s), 0 added step(s), 1 protected file(s) changed in the working tree since origin/main (merge base 230f6a003eb8); a code owner must approve each, and proctor diff without --brief lists every change.
```

With a mutants file, it adds a `PROCTOR NOTE:` line for each added scenario that no mutant names in `killed_by`, which is information, not a weakening: the agent should add a mutant the new scenario kills, so the scenario is shown to catch something rather than to repeat what the code does ([Information](../reference/diff.md#information)). It also adds a `PROCTOR NOTE:` line for each changed file outside the protected paths that the environment reads, such as an env file the up script sources, even when no protected file changed: if the file sets up the test rather than the application, it belongs in `protected_paths`. And it adds one for each such file whose added lines name Proctor or a binding's `user_agent` (`detects_proctor`), so a reviewer reads whether the application now tells a test apart. It prints nothing when there is neither a protected change nor such a note, and exits 0 either way; `--fail-on-weakening` makes it exit 1 on a weakening. [Comparing with the working tree](../reference/diff.md#comparing-with-the-working-tree) and [Brief output](../reference/diff.md#brief-output) give the details, and [`proctor diff` kinds](../reference/diff.md#proctor-diff-kinds) what each kind means.

The hooks below run this command with the `proctor` first on `PATH`, which needs `diff.working_tree` and `diff.brief` (`proctor version --features`). They do nothing when there is no `proctor` on `PATH`, when the folder isn't in a Git repository, or when it has no `proctor/proctor.yaml`, and print one line instead of the warning when `proctor diff` fails, such as for a base that isn't there. Each takes its base from:

1. `PROCTOR_BASE`, such as `origin/develop`;
2. else `git config proctor.base`;
3. else the branch `origin/HEAD` points at, as `git clone` sets it;
4. else `main`.

`PROCTOR_CONFIG` names another configuration than `proctor/proctor.yaml`, and `PROCTOR_HOOK=off` turns the hooks off. They set `PROCTOR_NO_UPDATE_CHECK=1`, so they never ask GitHub for the latest release.

## The Claude Code plugin

Proctor's repository is a Claude Code plugin marketplace with one plugin, `proctor`:

```sh
claude plugin marketplace add bezmoradi/proctor
claude plugin install proctor@proctor
```

It holds the [skill](#the-skill) and a `Stop` hook. After each of Claude's turns, the hook runs the warning in the repository Claude Code was started in, in the background (`async`, see Claude Code's [hooks reference](https://code.claude.com/docs/en/hooks)): Claude Code doesn't wait for it, and it can't keep the turn going or block anything. Claude Code hands what it prints to Claude at the start of its next turn, so Claude reads the warning before it goes on; Claude Code doesn't show it to you. A session that has gone idle gets it with your next message.

The hook prints the same warning once per session: it keeps a checksum of what it last printed for the session, in the plugin's data folder (`CLAUDE_PLUGIN_DATA`, else `$TMPDIR/proctor-stop-hook/`), and prints again only when the weakenings or the count change, or after a clean tree.

## A Git pre-push hook

`claude-plugin/hooks/git-pre-push.sh` in Proctor's repository is a Git `pre-push` hook. Copy it from a checkout of Proctor into the repository's hooks folder, which `git rev-parse --git-path hooks` names, `core.hooksPath` included:

```sh
cp /path/to/proctor/claude-plugin/hooks/git-pre-push.sh "$(git rev-parse --git-path hooks)/pre-push"
chmod +x "$(git rev-parse --git-path hooks)/pre-push"
```

For each branch a push sends, it compares the commit being pushed with its merge base with the base (`proctor diff --base <merge base> --head <commit> --brief`), so it judges what leaves the machine, not what is still uncommitted. It prints to stderr, skips tags and deletions, and always exits 0, so the push goes ahead. A team that wants a weakening to stop the push can run the same `proctor diff` with `--fail-on-weakening` in its own hook and exit with its status; CI still decides.

## Other agents

An agent tool that can run a shell command when the agent finishes, and show the agent its output, can run the warning's command as it is. How to set that up is in the tool's own documentation. The command needs no input, prints nothing on a clean tree and exits 0, so it never fails the agent's turn.

## A brief run

An agent that runs the scenarios needs what failed, not the whole output:

```sh
proctor run --brief
```

prints one line for each scenario that didn't pass, with its first failing or erroring step and that step's first failed assertion, expected and actual, hidden as the report hides them, then the `RESULT` line, and no progress lines ([Brief run output](../reference/cli.md#brief-run-output)). The exit code is the run's. [Reading a failed run](failures.md) says what to do with each line: the application is wrong until shown otherwise.

## The skill

`claude-plugin/skills/working-with-proctor/SKILL.md` teaches a coding agent to adopt Proctor in a repository, write specifications that pass its integrity checks, run `validate`, `run`, `diff` and `mutate`, read failures, and never weaken a specification to make a run pass. Its reference files, in `references/` beside it, pick the driver for each technology and the fake for each upstream service and set up the environment. They hold no reference of their own: they point to these pages, with links relative to the repository, and tell an agent working from an installed copy, which holds only `claude-plugin/`, to read the pages at the release tag of the `proctor` it runs. Claude Code loads it when a task matches it, or with `/proctor:working-with-proctor`; another agent can read the file as instructions.

## When a weakening is meant

Sometimes the agreed behavior really changed, and a weakening is the right change: an endpoint was retired, so its scenario goes. Keep the change, and say in the pull request which weakenings it makes and why, naming each `PROCTOR WEAKENING:` line or each kind and place `proctor diff` lists, so the code owner who must approve the protected change can judge it.
