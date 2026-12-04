# Proctor documentation

Each topic has one page. Guides say how to do a task; reference pages list every key, flag, field and rule for lookup.

## Start

- [README](../README.md): what Proctor is, how it works, and the quick start.
- [Concepts](concepts.md): the vocabulary and the model behind the checks: protected inputs, weakenings, acts and state checks, guards, drivers, bindings and modes.
- [Installation](guides/install.md): install, verify, update, install a pinned release in GitHub Actions with the `setup-proctor` action, and `requires`.
- [`examples/sample/`](../examples/sample/README.md): a users API checked end to end, to see Proctor working before you adopt it.

## Write and keep specifications

- [Writing specifications](guides/specifications.md): scenarios, sampling over time, step timeouts, tables (rows of several steps, setup and teardown, coverage), cleanup and its busy answers, environment invariants, fixtures and the application-log check.
- [Reading a failed run](guides/failures.md): the exit code, the first failing step, what came back, deciding whether the application, the environment or the agreed specification is wrong, running it again once, and what goes in an issue.
- [Approved transcripts and logs](guides/approvals.md): approve a scenario's whole story or its log once, and compare later runs with it.
- [Environments](guides/environments.md): the environment kit, a shell library for `prepare`, `up` and `down` that starts and stops processes, waits for them, writes credentials and the binding safely and gives each instance its own ports, makes read-only database users, and pinned recipes for a local AWS emulator, Redis with Sentinel and Kafka.
- [Parallel instances](guides/parallel-instances.md): let `proctor run` start the environment, split a run across several copies of it at once, and keep files together or on every copy.
- [Mutation testing](guides/mutation-testing.md): check that the specifications catch defects you declare, generate candidate mutants, and read the HTML report.
- [Repository drivers](guides/repository-drivers.md): keep your own driver, in any language, in the repository, and run it from the base commit, in a runtime image pinned by digest or on the CI machine.
- [Coding agents](guides/agents.md): warn an agent or a developer of a weakening before it is pushed, with the Claude Code plugin, a Git hook or any agent's hook, and teach agents Proctor with the plugin's skill.

## Run it in CI

- [Authoritative mode](guides/ci-github.md): what the trusted job checks, how GitHub must be configured, a suite that runs your own cli program, rehearsing a run locally, re-runs and change kinds.
- [`examples/github/`](../examples/github/README.md): the reference workflows, for an application image and for a cli suite, the CODEOWNERS file and branch protection settings, and how to adapt them.

## Look something up

- [Commands](reference/cli.md): every command, flag and default.
- [Configuration](reference/configuration.md): `proctor.yaml`, the binding, and environment variables.
- [Specification format](reference/specifications.md): validation rules, matchers, paths, references and state checks across drivers.
- [Driver protocol](reference/driver-protocol.md): the messages a driver in any language answers on stdin and stdout, the version handshake and what Proctor does with each answer.
- [Drivers](reference/drivers.md): each official driver's operations, facts, policy, binding and limits, and the simulators: faking fixed HTTPS hosts, the WebSocket services an application connects to and the OpenID Connect provider it logs users in through, running a sim in a container, reaching one from a client that refuses private addresses, and checking a fake you write yourself through its notebook.
- [Features](reference/features.md): every feature `proctor version --features` lists, what it means, and whether validation finds its use for `requires.features` (INT-22).
- [Rules](reference/rules.md): every rule ID a message can name, such as EXE-14 or INT-22, what it refuses and its exit code.
- [Reports and exit codes](reference/reports.md): exit codes, every result reason, and what each JSON report holds.
- [`proctor diff`](reference/diff.md): every kind of change it lists, and which ones are weakenings.

## Trust and internals

- [Security model](security-model.md): what Proctor enforces, what GitHub and the repository must enforce, what it assumes and doesn't guarantee, and what it reads, writes and sends.
- [Architecture](architecture.md): how a run flows, the packages and the repository's layout.
- [Development](development.md): build from source, the self-check, and releasing.
