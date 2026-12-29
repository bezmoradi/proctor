# Proctor documentation

Each topic has one page. Guides say how to do a task; reference pages list every key, flag, field and rule for lookup.

## Start

- [README](../README.md): what Proctor is, how it works, and the quick start.
- [Concepts](concepts.md): the vocabulary and the model behind the checks: protected inputs, weakenings, drivers, fakes and simulators, acts and state checks, guards, bindings and modes.
- [Installation](guides/install.md): install, verify, update, install a pinned release in GitHub Actions with the `setup-proctor` action, and `requires`.
- [Upgrading](guides/upgrading.md): what a project changes to move up from one release series to the next, for every series since 0.8.
- [`examples/sample/`](../examples/sample/README.md): a users API checked end to end, to see Proctor working before you adopt it.

## Write and keep specifications

- [Writing specifications](guides/specifications.md): scenarios, sampling over time, a refused act's state check, scenarios for one system, step timeouts, pacing and repeating a step, tables (rows of several steps, setup and teardown, coverage, a row for each state and move), cleanup and its busy answers, files a command wrote, environment invariants, fixtures, the application-log check, UUIDs the application requires, and dates and times with a fake clock.
- [The same result on every machine](guides/any-machine.md): wait for the right sign, compare your machine with the pipeline, run the suite once slowed down, and repair a scenario that depends on timing without weakening it.
- [Reading a failed run](guides/failures.md): the exit code, the first failing step, what came back, deciding whether the application, the environment or the agreed specification is wrong, running it again once, and what goes in an issue.
- [Approved transcripts and logs](guides/approvals.md): approve a scenario's whole story or its log once, and compare later runs with it.
- [Environments](guides/environments.md): how `proctor run` starts and stops the environment, the variables and folders its scripts get, one pair of scripts for your machine and CI, keeping an environment up while you work, and writing `prepare`, `up` and `down` in plain shell: ports and Compose projects of each instance's own, credentials and the binding written safely, waiting until a service answers, read-only database users, a local AWS emulator that can't reach real AWS, one-shot jobs, workers and watching a subprocess.
- [Parallel instances](guides/parallel-instances.md): split a run across several copies of the environment at once, give each its own state, and keep files together or on every copy.
- [Mutation testing](guides/mutation-testing.md): check that the specifications catch defects you declare, draft mutants with an agent, and read the HTML report.
- [Discovering cases](guides/discovery.md): run a discovery campaign with `proctor discover`: generate table rows from a domain for each column, check invariants after each step, implications on every fact and sequences of a template's steps, add a fake's fault to scenarios, compare the application with a reference build, run a catalogue's checks to see which requirements nothing checked, read counterexamples and inconclusive runs, and replay and promote what it finds.
- [Repository drivers](guides/repository-drivers.md): keep your own driver, in any language, in the repository, and run it from the base commit, in a runtime image pinned by digest or on the CI machine.
- [Coding agents](guides/agents.md): instructions to paste into `AGENTS.md` or `CLAUDE.md`, warn an agent or a developer of a weakening before it is pushed, with the Claude Code plugin, a Git hook or any agent's hook, and teach agents Proctor with its skill.

## Run it in CI

- [Authoritative mode](guides/ci-github.md): what the trusted job checks, how GitHub must be configured, a suite that runs your own cli program and rehearsing a run locally.
- [`examples/github/`](../examples/github/README.md): the reference workflows, for an application image and for a cli suite, the CODEOWNERS file, the environment scripts and branch protection settings, how to adapt them, and what Proctor's CI runs of them against a small application.

## Look something up

- [Commands](reference/cli.md): every command, flag and default.
- [Configuration](reference/configuration.md): `proctor.yaml`, the binding, and environment variables.
- [Specification format](reference/specifications.md): validation rules, matchers, paths, references and state checks across drivers.
- [Driver protocol](reference/driver-protocol.md): the messages a driver in any language answers on stdin and stdout, the version handshake and what Proctor does with each answer.
- [Drivers](reference/drivers.md): every official driver and simulator in one line each, with a page per family for its operations, facts, policy, binding and limits:
  - [HTTP, WebSocket, gRPC and MCP](reference/drivers/apis.md): `http` with host names, cookie jars and streams, `ws`, `grpc` and `mcp`.
  - [Browser](reference/drivers/browser.md): pages in headless Chrome, selectors, passkeys, storage, a fake clock and screenshots.
  - [Databases](reference/drivers/databases.md): `postgres`, `mysql`, `sqlite`, `mongodb`, `cassandra` and `redis`.
  - [Message brokers](reference/drivers/brokers.md): `kafka` and `rabbitmq`.
  - [AWS services](reference/drivers/aws.md): `dynamodb`, `sqs` and `lambda`, against local emulators.
  - [Programs, containers and files](reference/drivers/programs.md): `cli` with processes, programs on a terminal and `proctor-sandbox`, `compose`, `docker` and `fs`.
  - [Desktop](reference/drivers/desktop.md): a native application in an X11 session in a container.
  - [One-time codes](reference/drivers/totp.md): `totp`.
  - [Fakes](reference/drivers/fakes.md): the `fake` driver and the HTTP, WebSocket, OpenID Connect, mail, gRPC, SES and MCP simulators of `proctor-sim`, fakes you write yourself and the programs `proctor-spy` watches, faking fixed HTTPS hosts and AI models, running a simulator in a container, and reaching one from a client that refuses private addresses or ignores the proxy.
  - [Telemetry](reference/drivers/telemetry.md): `proctor-sim otel` and the `otel` driver.
- [Features](reference/features.md): every feature `proctor version --features` lists, what it means, and whether validation finds its use, for the lowest release `validate` names and INT-22.
- [Discovery campaigns](reference/discovery.md): the discovery file `proctor discover` reads, every key, its limits and the classes `required` may name.
- [Proofs](reference/proofs.md): the proof files `proctor prove` reads, what a rule may say, what the results mean, and the Go it translates.
- [Language programs](reference/language-programs.md): how a driver of yours lets `proctor prove` settle functions of another language: the form of a translation, running the function, the limits, and testing it.
- [Rules](reference/rules.md): every rule ID a message can name, such as EXE-14 or INT-22, what it refuses and its exit code.
- [Reports and exit codes](reference/reports.md): exit codes, every result reason, and what each JSON report holds.
- [`proctor diff`](reference/diff.md): every kind of change it lists, and which ones are weakenings.

## Trust and internals

- [Security model](security-model.md): what Proctor enforces, what GitHub and the repository must enforce, what it assumes and doesn't guarantee, and what it reads, writes and sends.
- [Architecture](architecture.md): how a run flows, the packages and the repository's layout.
- [Development](development.md): build from source, the self-check, and releasing.
