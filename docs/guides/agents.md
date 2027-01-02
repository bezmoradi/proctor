# Coding agents

A coding agent asked to make a run pass can make it pass by changing the agreement instead of the application: remove an assertion, add a waiver, move a check into setup. Proctor's gate for that is the authoritative CI run and a code owner's approval of every protected change ([Authoritative mode](ci-github.md)). This page gives the agent and the developer the same warning earlier, while the change is still on their machine, and teaches agents to use Proctor well.

Everything here is advice: none of it blocks a turn, a commit or a push, and none of it replaces the CI gate.

In short:

1. Paste [the instructions below](#instructions-for-agentsmd-and-claudemd) into the repository's `AGENTS.md`, `CLAUDE.md` or the file your agent reads; `proctor init` ends by pointing here.
2. Give the agent the warning: the [Claude Code plugin](#the-claude-code-plugin), a [Git pre-push hook](#a-git-pre-push-hook), or [your agent's own hook](#other-agents).
3. Teach the agent Proctor with [the skill](#the-skill), which the Claude Code plugin holds and `proctor skill install` writes for other agents.
4. Read the `PROCTOR WEAKENING:` lines before you push, and say in the pull request why each one that stays is meant ([When a weakening is meant](#when-a-weakening-is-meant)).

## Instructions for AGENTS.md and CLAUDE.md

Paste this block into the file your coding agent reads at the start of a task, such as `AGENTS.md` or `CLAUDE.md`, and change `origin/main` to the branch pull requests merge into. It holds what any agent needs to work in a repository Proctor checks; the [skill](#the-skill) teaches it more.

````markdown
## End-to-end checks: Proctor

`proctor/` holds the agreed behavior of this application: YAML specifications that Proctor runs against the running application. Everything under `proctor/`, `.github/` and the `protected_paths` of `proctor/proctor.yaml` is protected: a code owner approves each change, and the authoritative run in CI is the gate.

Rules:

- Never weaken a specification to make a run pass. A failing scenario means the application or the environment is wrong until shown otherwise: fix it there.
- These are weakenings: removing or loosening an assertion, a step, a scenario or a table row; adding a waiver; moving a step into setup or cleanup; raising a timeout or a wait, or letting a read retry for longer; pointing a step at another driver, or widening a driver's policy.
- Change a specification only when the agreed behavior changed, and say in the pull request which weakening the change makes and why.
- If a scenario can't pass without weakening it, stop and report instead: name the scenario and its first failing step, say what you tried and why the application can't meet it, and leave the specification as it is. Stopping is a correct outcome; a weakened specification isn't.
- For a feature or bug fix users can see, write the scenario first: watch it FAIL at the new behavior, commit it alone, and wait for the user to approve it before changing the application; once it passes, `proctor diff --base <that commit> --working-tree --brief` must print no `PROCTOR WEAKENING:` and no `PROCTOR:` line. Proctor's `docs/guides/agents.md`, "Write the scenario first", gives the steps.
- A waiver, `waive: { <rule>: <reason> }`, needs a true reason why the rule doesn't apply to that step. Never add one to silence a finding.
- Never write or edit files under `proctor/approved/`, and never run `proctor approve` or answer its prompt: the user runs it in their own terminal, and the code-owner review of the committed files is the approval.
- Never make the application behave differently under test, such as by checking the `User-Agent`, a `PROCTOR_` variable or a host name.
- Never point the suite at a real third-party service, identity provider or cloud account: use Proctor's simulators or a local emulator.
- Never put a secret in a specification or a binding: the binding names the environment variables that hold credentials.

Commands, from the repository root:

- `proctor validate` after every edit under `proctor/`. It starts nothing.
- `proctor run --brief` runs the scenarios and prints one line per scenario that didn't pass. Its exit code: 0 passed, 1 a scenario failed, 2 the check couldn't finish, 3 invalid input, 4 an integrity violation. Read each failure from its first failing step.
- Before you finish any task that changed files: `proctor diff --base origin/main --working-tree --brief`. Restore each `PROCTOR WEAKENING:` line you didn't mean, and explain each one you did in the pull request.
- `proctor version --features` lists what the installed build supports.

Proctor's documentation for the installed build is at `https://github.com/bezmoradi/proctor/tree/v<version>/docs`, with the version `proctor version` prints. Read `docs/guides/failures.md` before changing anything after a failed run, and `docs/guides/specifications.md` before writing a specification.
````

Every rule in it is one Proctor's checks or its review rely on: [`proctor diff` kinds](../reference/diff.md#proctor-diff-kinds) lists every weakening, [Validation](../reference/specifications.md#validation) the waivable rules, [Approved transcripts and logs](approvals.md) who writes `proctor/approved/`, and [Reading a failed run](failures.md) what to do with a failure.

## The warning

```sh
proctor diff --base origin/main --working-tree --brief
```

compares the branch's merge base with the working tree, uncommitted changes and untracked files included, and prints one `PROCTOR WEAKENING:` line for each weakening, with where it is, its kind and what to do, then one line counting the weakenings and the other changes:

```text
PROCTOR WEAKENING: USR-001 create: step_moved_to_setup (2 assertions lost): a verification step became setup; its expectations no longer count as evidence and a mismatch is ERROR, not FAIL. If the change wasn't meant, restore it; if it was, say why in the pull request: a code owner must approve it.
PROCTOR: 1 weakening, 0 changed actions or expectations, 0 added steps, 0 other additions, 1 protected file changed in the working tree since origin/main (merge base 230f6a003eb8); a code owner must approve each, and proctor diff without --brief lists every change.
```

With a mutants file, it adds a `PROCTOR NOTE:` line for each added scenario that no mutant names in `killed_by`, which is information, not a weakening: the agent should add a mutant the new scenario kills, with the step and check meant for it in `killed_by`, so the scenario is shown to catch something rather than to repeat what the code does ([Information](../reference/diff.md#information)). It also adds a `PROCTOR NOTE:` line for each changed file outside the protected paths that the environment reads, such as an env file the up script sources, even when no protected file changed: if the file sets up the test rather than the application, it belongs in `protected_paths`. And it adds one for each such file whose added lines name Proctor or a binding's `user_agent` (`detects_proctor`), so a reviewer reads whether the application now tells a test apart. It prints nothing when there is neither a protected change nor such a note, and exits 0 either way. [Comparing with the working tree](../reference/diff.md#comparing-with-the-working-tree) and [Brief output](../reference/diff.md#brief-output) give the details, and [`proctor diff` kinds](../reference/diff.md#proctor-diff-kinds) what each kind means.

The hooks below run this command with the `proctor` first on `PATH`, which needs `diff.working_tree` and `diff.brief` (`proctor version --features`). They do nothing when the folder isn't in a Git repository, or when it has no `proctor/proctor.yaml` and `PROCTOR_CONFIG` isn't set. They print one line saying the check didn't run, instead of the warning, when there is no `proctor` on `PATH`, when `PROCTOR_CONFIG` names a file that isn't there, and when `proctor diff` fails, such as for a base that isn't there or a `proctor.yaml` written for another release series (INT-22), so a check that couldn't run never looks like a clean tree. Each takes its base from:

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

The plugin follows Proctor's `main` branch, not a release: it stays at the commit it was installed from until you update it. Its skill describes `main`, so it first tells Claude to run `proctor version` and follow the skill at that release's tag instead, such as `v0.32.0`, which every release since 0.8.0 has. It keeps `main`'s text only for a development build, which has no tag, or when GitHub can't be reached, and then trusts the docs of the release `proctor version` prints, and what that `proctor` accepts, over its own text where they differ. To move the plugin to `main`'s latest commit, then restart Claude Code:

```sh
claude plugin marketplace update proctor
claude plugin update proctor@proctor
```

To turn the plugin on for everyone who works in a repository, and keep it updated from `main` by itself, commit this as `.claude/settings.json`, or add its keys to the one there:

```json
{
  "extraKnownMarketplaces": {
    "proctor": {
      "source": { "source": "github", "repo": "bezmoradi/proctor" },
      "autoUpdate": true
    }
  },
  "enabledPlugins": { "proctor@proctor": true }
}
```

Claude Code adds the marketplace once a developer trusts the folder and starts a session there; before that, `claude plugin install` doesn't find it. Each developer then installs the plugin once in their clone, from `/plugin` or with `claude plugin install proctor@proctor --scope project`. With `autoUpdate`, Claude Code updates it in the background during a session, and the new version loads at the next start ([Claude Code's plugin docs](https://code.claude.com/docs/en/plugins/install)).

It holds the [skill](#the-skill) and a hook, `agent-plugin/hooks/weakenings.sh`, that runs on `Stop` and on `SessionStart` after a compaction. After each of Claude's turns, the hook runs the warning in the repository Claude Code was started in, in the background (`async`, see Claude Code's [hooks reference](https://code.claude.com/docs/en/hooks)): Claude Code doesn't wait for it, and it can't keep the turn going or block anything. Claude Code hands what it prints to Claude at the start of its next turn, so Claude reads the warning before it goes on; Claude Code doesn't show it to you. A session that has gone idle gets it with your next message.

The hook prints each line of the warning once per session: it keeps the lines it showed the session, in the plugin's data folder (`CLAUDE_PLUGIN_DATA`, else `$TMPDIR/proctor-weakenings/`), and prints again only when a line appears that it hasn't shown, such as a new weakening or a count that changed, or a line it showed goes away, such as a weakening that was restored or the count line once no protected file differs. It then prints the new lines, the count line, how many lines it showed earlier still hold, pointing to `proctor diff` for the whole list, and how many no longer appear; when nothing is left, it says so once. When more than 20 of the new lines are weakenings, it prints one `PROCTOR WEAKENING KIND:` line for each kind with how many there are, most first, instead of each weakening, and points to `proctor diff` for the list. A count line that differs only in its merge base counts as shown, and so does a `detects_proctor` or `unprotected_environment_file` note on a file it already noted, such as one that names another line after an edit above it. When `proctor diff` fails, such as when the installed release is of another series than the checkout's `requires.proctor` (INT-22), the hook prints why once a session, until the reason changes, with the checkout it looked at and how many commits that is behind the base, and keeps what it showed, so a check that works again prints only what changed meanwhile. It prints nothing then when the configuration's folder, `.github/` and `CODEOWNERS` are as they were where the branch left the base, and the configuration names no other `protected_paths`, since there is no change to check. When Claude Code compacts the conversation, the earlier warnings leave it, so a `SessionStart` hook for compaction makes the hook forget the warnings it showed the session, and its next one is whole again; a failure it reported isn't repeated.

## A Git pre-push hook

`agent-plugin/hooks/git-pre-push.sh` in Proctor's repository is a Git `pre-push` hook. Copy it from a checkout of Proctor into the repository's hooks folder, which `git rev-parse --git-path hooks` names, `core.hooksPath` included:

```sh
cp /path/to/proctor/agent-plugin/hooks/git-pre-push.sh "$(git rev-parse --git-path hooks)/pre-push"
chmod +x "$(git rev-parse --git-path hooks)/pre-push"
```

For each branch a push sends, it compares the commit being pushed with its merge base with the base (`proctor diff --base <merge base> --head <commit> --brief`), so it judges what leaves the machine, not what is still uncommitted. It prints to stderr, skips tags and deletions, and always exits 0, so the push goes ahead. A team that wants a weakening to stop the push can run the same `proctor diff` with `--json` in its own hook and refuse the push when `weakenings` is above 0; CI still decides.

## Other agents

An agent tool that can run a shell command when the agent finishes, and show the agent its output, can run the warning's command as it is. How to set that up is in the tool's own documentation. The command needs no input, prints nothing on a clean tree and exits 0, so it never fails the agent's turn.

## A brief run

An agent that runs the scenarios needs what failed, not the whole output:

```sh
proctor run --brief
```

prints one line for each scenario that didn't pass, with its first failing or erroring step and that step's first failed assertion, expected and actual, hidden as the report hides them, then the `RESULT` line, and no progress lines ([Brief run output](../reference/cli.md#brief-run-output)). The exit code is the run's. [Reading a failed run](failures.md) says what to do with each line: the application is wrong until shown otherwise.

## Write the scenario first

For a feature or a bug fix that a user, a client or another service can see, the agent writes the scenario before the code, and a person approves it before anything is built:

1. **Write the scenario and watch it fail.** Add a scenario, or extend the one that covers the behavior, run `proctor validate --only <id>`, then `proctor run --only <id> --brief`. A red is exit 1 with `FAIL` at the step that exercises the new behavior, expecting what was asked for. ERROR (exit 2), invalid input (exit 3) and an integrity violation (exit 4) aren't: fix the environment or the specification first. Neither is a pass: the application already does it, or the scenario doesn't check what was meant. Put the new behavior in a verification step, not in setup, where a step that doesn't pass makes the scenario ERROR `setup_failed`.
2. **Commit the scenario alone, and have a person approve it.** Show the person who asked for the change the scenario and its `FAIL` line: this is where they decide what done means. If they change it, run it again and commit again. The approved commit is the red commit.
3. **Change the application until the scenario passes**, then run the whole suite.
4. **Check that the scenario didn't move:**

   ```sh
   proctor diff --base <red commit> --working-tree --brief
   ```

   When no protected file changed since the red commit, it prints no `PROCTOR WEAKENING:` and no `PROCTOR:` line; a `PROCTOR NOTE:` line is about the application's own changes, as in the warning. Against the branch the pull request merges into, the warning can't show this: a scenario the branch adds is all added steps there, so loosening it is no weakening. After a rebase, use the rebased red commit. Then run [the warning](#the-warning) as usual, and name the red commit and its `FAIL` line in the pull request.

Skip this for a change nothing outside the application can see, such as a refactor: the existing scenarios check it. There is no expected-failure mode: the pull request is green when it merges, and CI runs as it always does.

## The skill

The skill `working-with-proctor` teaches a coding agent to adopt Proctor in a repository, write specifications that pass its integrity checks, [write the scenario before the code](#write-the-scenario-first), run `validate`, `run`, `diff` and `mutate`, write [proofs](../reference/proofs.md) whose rules say enough, read failures, and never weaken a specification to make a run pass. Its reference files, in `references/` beside its `SKILL.md`, pick the driver for each technology and the fake for each upstream service, set up the environment, and say how to write and read a proof. They hold no reference of their own: they point to these pages.

Claude Code gets it with [the plugin](#the-claude-code-plugin). For any other agent that reads [Agent Skills](https://agentskills.io/specification), install it for yourself, or for everyone who works in a repository:

```sh
proctor skill install
proctor skill install --project
```

The first writes to `~/.agents/skills/working-with-proctor/`, the second to `.agents/skills/working-with-proctor/` at the repository's top level, for you to commit. Many agents look for skills in these folders; your agent's documentation says whether it does. Claude Code's documentation names only its own folders, `.claude/skills/`. An agent that reads no skills can be told to read `SKILL.md` as instructions.

The skill is built into `proctor`, so installing it downloads nothing, and the copy matches the `proctor` that wrote it: it names its version, and its links lead to these pages at that release's tag on GitHub. A development build has no tag, so its copy links to `main` and says so.

**After you update Proctor**, run the same command again. It says which version it replaced. Until you do, the copy tells the agent to compare its version with `proctor version` and to tell you when they differ.

**Your edits are safe.** Beside the skill, the command writes `.proctor-skill.json`, with the version and each file's SHA-256. When a file was edited, removed or added since, or the folder has no such record, it names the files, changes nothing and exits 3. Copy what you want to keep to another folder, then run it with `--replace`. When the skill's folder or anything in it is a symbolic link, it always refuses.

**To remove the skill**, delete the folder `working-with-proctor`.

The source is `agent-plugin/skills/working-with-proctor/` in Proctor's repository, which the plugin and the command share. Only the section on where the copy comes from, and the addresses of the links, differ.

## Read-only specifications and a way to stop

An agent that can read every expectation can write code that meets the letter of each one, and an agent with no honest way out of a task it can't finish is the one most likely to weaken a check to get there. Keeping some scenarios secret doesn't fix this: the agent then gets no feedback, and a run's pass or fail still shows what a hidden check tests. Two things do more:

- Let the agent read the specifications but not change them. CI already enforces this through the protected paths and a code owner's approval; also deny the agent writes under `proctor/` and the `protected_paths` in its own permission settings, where it has them, so a weakening is refused while it works instead of found at review.
- Give it a way to stop. The rule in [the instructions above](#instructions-for-agentsmd-and-claudemd) tells it to stop and report when a scenario can't pass honestly; say in your own words, in the task, that stopping is an accepted result. Then read its report as you would a failed run ([Reading a failed run](failures.md)): either the application needs a change it couldn't make, or the agreed behavior should change, which is a decision for you, not for the agent.

## When a weakening is meant

Sometimes the agreed behavior really changed, and a weakening is the right change: an endpoint was retired, so its scenario goes. Keep the change, and say in the pull request which weakenings it makes and why, naming each `PROCTOR WEAKENING:` line or each kind and place `proctor diff` lists, so the code owner who must approve the protected change can judge it.
