# Proctor

Proctor checks that an application still does what people agreed it should do, and refuses to report a pass when the agreement itself was quietly changed. It is for codebases where AI coding agents change the code, the tests and the test configuration in the same pull request.

- The expected behavior lives in YAML specifications under a protected folder, and people approve changes to them through code-owner review.
- A trusted CI job runs every listed scenario against the application built from the tested commit and records what it checked. Proctor approves nothing; GitHub's branch protection does, using Proctor's check and report as evidence.
- Static integrity checks and a semantic diff of protected changes list weakenings first.
- Official drivers:
  - **Web and APIs:** HTTP (with streams and binary, large and file bodies), gRPC (unary and streaming calls checked against your `.proto` files), WebSocket, a headless browser, and Model Context Protocol (MCP) servers.
  - **Databases, read-only:** PostgreSQL, MySQL and MariaDB, MongoDB, SQLite, Apache Cassandra, and Redis (with Pub/Sub).
  - **Messaging:** Kafka (producing, receiving without a consumer group, and reading a consumer group's lag) and RabbitMQ (publishing, subscribing to what is published, and reading a queue's depth).
  - **AWS:** DynamoDB, SQS, SES, and Lambda handlers running locally under the Runtime Interface Emulator.
  - **Programs and files:** command-line programs, one-shot jobs of Docker Compose services run in the image the binding pins, files (read-only, never following a link), Docker (read-only), and native desktop applications in an X11 session.
  - **Telemetry and sign-in:** OpenTelemetry and time-based one-time codes (TOTP).
  - **Fakes**, which [stand in for the services the application calls](docs/concepts.md#drivers-fakes-and-simulators): one `fake` driver reads what the application sent to `proctor-sim`, Proctor's own simulator for HTTP, WebSocket, gRPC, OpenID Connect, mail (SMTP and IMAP), SES and MCP services, to a fake you write yourself in any language, or to a program it starts, through `proctor-spy`; `proctor-sim otel` receives its OpenTelemetry.
- Your own drivers, in any language, can live in your repository.
- Exact JSON assertions, text matchers, time-based checks with per-step timeouts, and tables whose rows run one step or several and can cover every combination, every pair or every value of declared dimensions.
- The application-log check, approved transcripts, approved logs, mutation testing, and local runs split across several copies of the environment at once.
- `proctor version --features` tells a wrapper what a build supports, and the release that brought each feature.

## How it works

- **Protected inputs.** The specifications, `proctor.yaml` and the files they name live under `proctor/`. That folder, `.github/`, `.gitattributes`, `.gitmodules`, `.lfsconfig`, CODEOWNERS and any `protected_paths` are protected inputs: a change to them needs a code owner's approval, and `proctor diff` lists it with weakenings, such as a removed assertion or an added waiver, first.
- **Local mode**, for development: `proctor validate` checks the specifications without contacting the application, and `proctor run` starts the application with your [environment scripts](docs/guides/environments.md) under `environment` in `proctor.yaml`, runs the specifications against it and stops it, on several [instances](docs/guides/parallel-instances.md) at once when the project allows them, or against one kept up between runs with `proctor env up`. Every local `RESULT:` line says `local, non-authoritative`.
- **Authoritative mode**, for the trusted CI job: `proctor run --authoritative` reads every protected input from the tested commit, verifies the job's GitHub Actions identity, lists every protected change as "approval required", starts the environment with the base commit's scripts, or with the tested commit's once a code owner approved its head, and writes the JSON report and job summary that the required check and the reviewers rely on. See [Authoritative mode](docs/guides/ci-github.md).

## The cheap way out, caught

An agent told to make a failing run pass can change the specifications instead of the application. Each shortcut below was made in a scratch repository, and the right column is what `proctor diff` printed for it. Every change under `proctor/` needs a code owner's approval, weakening or not; weakenings are listed first. [Coding agents](docs/guides/agents.md) shows the agent the same lines before it pushes.

| Shortcut | What `proctor diff` lists |
|---|---|
| Remove an assertion | `assertion_removed (1 assertion lost): equal $.body.role is no longer asserted` |
| Loosen `equal` to `present` | `assertion_weakened: equal $.body.error became present $.body.error` |
| Delete the read that checks an act, and waive the check | `step_removed (3 assertions lost)` and `rule_waived: EXE-07 waived: <reason>` |
| Move a check into setup | `step_moved_to_setup (2 assertions lost)` |
| Give a step a longer `timeout` | `step_timeout_longer: timeout 9s added` |
| Let a read retry until it passes | `time_check_changed: (none) became eventually within 60s every 1s` |
| Delete a scenario | `scenario_removed (2 assertions lost)` |
| Add a scenario that waives its checks | `rule_waived: the scenario is added with EXE-07 waived` and `rule_waived: … with EXE-09 waived`, listed as additions |
| Point a step at a fake | `driver_changed: do http.request became sim.request` |
| Expect what the application now returns | `USR-002 read equal $.status: 404 -> 500`, a changed expectation, not a weakening |
| Edit an approved transcript | `approved transcript proctor/approved/users/USR-002.transcript.yaml: … 1 line removed and 1 added`, a changed expectation |
| Change the binding the `up` script writes | `modified  proctor/env/up.sh  approval required`, a protected change |

Leaving a specification out of the manifest isn't in the table, because `validate` and `run` refuse it before anything runs (INT-05).

## Install

```sh
curl -fsSL https://github.com/bezmoradi/proctor/releases/latest/download/install.sh | sh
```

The script runs on linux and darwin, amd64 and arm64, checks the archive's SHA-256, and installs `proctor`, its drivers, the simulators, `proctor-sandbox` and `proctor-spy` into `~/.local/bin`. [Installation](docs/guides/install.md) covers verifying the script first, other folders, updating, pinning a release in CI and `requires`.

Every Proctor release keeps working as published. A new minor release may rename or remove a command, flag, configuration key, specification field or rule, a patch release breaks nothing, and older releases get no fixes. Your project names the release series it's written for (`requires.proctor: "0.32"`), or the lowest release of it with every feature it uses (`"0.32.2"`), and a release of another series, or an earlier one, refuses it, so a new release changes nothing for you until you install it and make the edits [Upgrading](docs/guides/upgrading.md) lists ([Requirements](docs/guides/install.md#requirements)).

## Quick start

With Proctor installed, from your application's repository root:

```sh
proctor init
```

It writes a starting `proctor/` folder with five files and prints the next steps, with links to the CI setup and to [instructions for coding agents](docs/guides/agents.md#instructions-for-agentsmd-and-claudemd). It runs no Git and contacts nothing; it only looks for a `.git` folder. It refuses (exit 3) when any of the five files exists, when `proctor/` or a folder in it is a symbolic link or not a folder, and when run below a Git repository's root; it writes nothing when it fails (exit 2). In a folder named `my-api`:

```yaml
# proctor/proctor.yaml
project: my-api
manifest: manifest.yaml
requires:
  proctor: "<series>"   # the release series of the proctor that ran init, such as "0.32"
drivers:
  http: { official: http }
identities:
  anonymous: { type: none }
environment:
  up: env/up.sh
  down: env/down.sh
```

```yaml
# proctor/manifest.yaml
specifications:
  - id: health
    path: specs/health.yaml
```

```yaml
# proctor/specs/health.yaml
scenarios:
  - id: HLT-001
    name: The application answers its health check
    steps:
      - id: ready
        do: http.request
        identity: anonymous
        with:
          method: GET
          path: /readyz
        expect:
          equal:
            $.status: 200
            $.body.status: ok
```

The scenario claims that `GET /readyz` answers 200 with the JSON body `{"status": "ok"}`. Change that claim to what your application's health endpoint answers: a 2xx step must claim what the response holds (EXE-03), and the run fails until the claim matches. `proctor run` runs the environment's `up` script before the scenarios and its `down` script after them. The `up` that `init` writes starts nothing: it writes the binding, which tells Proctor where the application runs, and `down` does nothing. `proctor/env/up.sh`:

```sh
#!/bin/sh
set -eu
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<'EOF'
environment: local
drivers:
  http:
    base_url: http://127.0.0.1:8080
    user_agent: proctor-local/0
    ready_path: /readyz
EOF
```

`--project`, `--base-url` and `--ready-path` set `project`, `base_url`, and both `ready_path` and the scenario's `path`. Then, from the repository root, with the application running at that address:

```sh
proctor validate
proctor run
```

When you'd rather have each run start and stop the application, make `up.sh` start it before it writes the binding and `down.sh` stop it; [Environments](docs/guides/environments.md) shows a pair that does, and a CI job starts the environment from the same scripts.

`validate` needs neither the application nor a Git repository, only [Git](docs/guides/install.md#git) itself: in a folder that isn't in a repository it reads the files as they are and says `not a Git repository: the folder was read as it is` (`"git": false` with `--json`); with `--commit` it needs a repository, and so does every other command that reads the repository. The run waits for `/readyz` (set `ready_path` to your application's health endpoint), executes every listed scenario and prints `RESULT: PASSED (exit 0, local, non-authoritative)` when they all pass, which for the starting scenario holds once its claim matches what your health endpoint answers. Add `--json` for the machine-readable report. When one doesn't, [Reading a failed run](docs/guides/failures.md) says what to read first and what to change.

To see Proctor working before you adopt it, follow [`examples/sample/README.md`](examples/sample/README.md). It starts a users API with PostgreSQL, Kafka and OpenTelemetry in Docker Compose, checks it with official drivers, breaks one agreed behavior to show the failing scenario, and runs the mutants. CI runs it on every pull request.

Next, say what the application does. This specification creates a user and reads it back; list it in the manifest as `- { id: users, path: specs/users.yaml }`:

```yaml
# proctor/specs/users.yaml
scenarios:
  - id: USR-001
    name: A created user can be read back
    steps:
      - id: create
        do: http.request
        identity: anonymous
        with:
          method: POST
          path: /api/v1/users
          body: { name: "Ada ${run.id}" }
        expect:
          equal:
            $.status: 201
            $.body.message: Created user successfully
        save: { user_id: $.body.data }
      - id: read
        do: http.request
        identity: anonymous
        with:
          method: GET
          path: "/api/v1/users/${user_id}"
        expect:
          equal:
            $.status: 200
            $.body.data.id: "${user_id}"
            $.body.data.name: "Ada ${run.id}"
```

For CI, see [Authoritative mode](docs/guides/ci-github.md) and [`examples/github/`](examples/github/README.md).

## Documentation

[docs/README.md](docs/README.md) lists every page:

- [Concepts](docs/concepts.md): the vocabulary and the model behind the checks.
- [Installation](docs/guides/install.md): how to install, verify, update and pin a release.
- [`examples/sample/`](examples/sample/README.md): a users API checked end to end, to see Proctor working.
- [Writing specifications](docs/guides/specifications.md): scenarios, tables, cleanup, invariants, fixtures and the log check.
- [Reading a failed run](docs/guides/failures.md): what to read first when a run doesn't pass, and what to change.
- [Approved transcripts and logs](docs/guides/approvals.md): approve a scenario's story or log once, and compare later runs with it.
- [Environments](docs/guides/environments.md): writing `prepare`, `up` and `down` in plain shell, one pair for your machine and CI.
- [Parallel instances](docs/guides/parallel-instances.md): one run split across several copies of the environment.
- [Mutation testing](docs/guides/mutation-testing.md): how to check that the specifications catch the defects you declare.
- [Repository drivers](docs/guides/repository-drivers.md): your own driver, in any language, kept in the repository and run from the base commit in authoritative mode.
- [Coding agents](docs/guides/agents.md): instructions to paste into `AGENTS.md` or `CLAUDE.md`, warn an agent of a weakening before it pushes, and teach agents Proctor with its skill.
- [Authoritative mode](docs/guides/ci-github.md): the trusted CI job, and how GitHub must be configured for it.
- [`examples/github/`](examples/github/README.md): the reference workflows, CODEOWNERS file, environment scripts and branch protection settings, which CI runs against a small application.
- [Commands](docs/reference/cli.md): every command, flag and default.
- [Configuration](docs/reference/configuration.md): `proctor.yaml`, the binding and the environment variables.
- [Specification format](docs/reference/specifications.md): validation rules, matchers, paths, references and state checks.
- [Drivers](docs/reference/drivers.md): every official driver and simulator in one line, with a page per family for its operations and limits.
- [Driver protocol](docs/reference/driver-protocol.md): the messages a driver in any language answers on stdin and stdout, the version handshake and what Proctor does with each answer.
- [Features](docs/reference/features.md): every feature `proctor version --features` lists.
- [Rules](docs/reference/rules.md): every rule ID a message can name, such as EXE-14, and what it refuses.
- [Reports and exit codes](docs/reference/reports.md): exit codes, result reasons and what each JSON report holds.
- [`proctor diff`](docs/reference/diff.md): every kind of change it lists, and which ones are weakenings.
- [Security model](docs/security-model.md): what Proctor enforces and assumes, and what it reads, writes and sends.
- [Architecture](docs/architecture.md): how a run flows, the packages and the repository's layout.
- [Development](docs/development.md): working on Proctor itself: building, the self-check and releasing.

## Contributing

We accept issues, not pull requests. Report a bug or suggest an idea or an improvement in an issue, and we analyze it and make the change ourselves: [CONTRIBUTING.md](CONTRIBUTING.md) says how.

## Author

This project is maintained by [Bez Moradi](https://github.com/bezmoradi).

## License

Proctor is licensed under [MIT](LICENSE).
