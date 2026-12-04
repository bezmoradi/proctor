# Architecture

`proctor` is one Go program. It reads the protected inputs, checks them, and runs each step through a driver: a separate program it starts and speaks to with JSON-RPC 2.0 over the driver's stdin and stdout ([Driver protocol](reference/driver-protocol.md)). Drivers send every step's requests and queries. `proctor` itself contacts only GitHub (the update check, and in authoritative mode the OIDC keys and the CODEOWNERS API) and, with `app_logs.otel`, the `proctor-sim-otel` receiver.

## A run

```mermaid
flowchart LR
  cmd["commands: proctor run"] -->|"configuration, manifest, specifications"| integrity["integrity: load, validate, integrity checks"]
  integrity -->|"checked specifications"| runner["runner: scenarios, cleanup, invariants"]
  runner -->|"hello, configure, validate, prove, ready, call, close"| driver["driver program"]
  driver -->|"request or query"| app["application and its services"]
  driver -->|"fact"| runner
  runner -->|"results"| cmd
  cmd -->|"terminal, JSON report, job summary"| out["outputs"]
```

With `environment` and no `--binding`, `commands` runs the environment's scripts (`lifecycle`), one runner for each instance at once, and merges their results into one report. `proctor env` runs the same scripts for an instance that stays up between runs, and `--base-environment` runs the base commit's, copied from its Git objects. In authoritative mode, `commands` also verifies the job's identity and asks GitHub for CODEOWNERS errors (`github`), reads the inputs from the tested commit (`gitrepo`), and lists the protected changes against the base (`protdiff`), before any driver starts.

## Packages

`.go-arch-lint.yml` lists which package may import which, and `scripts/check-arch.sh` enforces it in CI, together with the rule that `internal/model`, `internal/expr`, `internal/transcript` and `internal/strictyaml` touch no files, processes or network.

| Package | Responsibility |
|---|---|
| `cmd/proctor`, `internal/commands` | The command line: flags, modes, terminal output, reports, the update check |
| `internal/model` | The types of `proctor.yaml`, the manifest, specifications, tables and bindings |
| `internal/strictyaml` | Strict YAML decoding: unknown and duplicate keys, anchors, aliases and tags are refused |
| `internal/expr` | Fact paths and `${...}` references |
| `internal/integrity` | Loading the protected inputs from the working tree or a commit, validation, integrity checks and `requires` |
| `internal/runner` | Starting the drivers, readiness and proofs, running fixtures, scenarios, tables, cleanup and invariants, matching expectations, scrubbing |
| `internal/transcript`, `internal/applogs` | Approved transcripts, and reading, checking and approving application logs |
| `internal/protdiff` | The semantic diff of protected changes and weakenings |
| `internal/gitrepo`, `internal/github` | Reading Git objects; GitHub's OIDC token and CODEOWNERS API |
| `internal/lifecycle` | [Environment scripts](guides/environments.md) and their `PROCTOR_ENV_FILE`, instance slots, and the plan that shares files among instances |
| `internal/mutate`, `internal/mutgen`, `internal/mutreport` | Mutation runs, generating mutants, and the HTML report |

## Repository layout

| Path | Contents |
|---|---|
| `cmd/proctor`, `internal/` | The CLI |
| `cmd/proctor-spy/` | `proctor-spy`, which records how the application starts another program ([Watching a subprocess](guides/environments.md#watching-a-subprocess)) |
| `drivers/<name>/` | The official drivers, one Go module each (`browser`, `cassandra`, `cli`, `compose`, `desktop`, `docker`, `dynamodb`, `fs`, `grpc`, `grpcstub`, `http`, `kafka`, `lambda`, `mailstub`, `mcp`, `mongodb`, `mysql`, `notebook`, `oidcstub`, `otel`, `postgres`, `rabbitmq`, `redis`, `ses`, `sqlite`, `sqs`, `stub`, `totp`, `ws`, `wsstub`) |
| `drivers/cli/cmd/proctor-sandbox/`, `drivers/cli/sandbox/` | `proctor-sandbox`, which runs a cli command in a locked-down container, and its options, which the cli driver reads too to prove `sandbox` ([proctor-sandbox](reference/drivers/programs.md#proctor-sandbox)) |
| `protocol/` | The Go module `github.com/bezmoradi/proctor/protocol`, Proctor's own implementation of the [driver protocol](reference/driver-protocol.md), shared by `proctor` and the official drivers and not offered to drivers outside this repository, which implement the protocol themselves ([Writing a driver](guides/repository-drivers.md#writing-a-driver)); `protocol/simprobe/` is the `not_a_sim` probe the drivers of an application share ([Fakes standing in for the application](reference/drivers/fakes.md#fakes-standing-in-for-the-application)); `protocol/cmd/proctor-driver-fake/` is a driver with test operations (`echo`, `fail`, `sleep`, `open`, `poke`, `die`) that no release ships |
| `simulators/grpc/` | `proctor-sim-grpc`, a gRPC fake for the grpcstub driver |
| `simulators/http/` | `proctor-sim-http`, a general HTTP fake for the stub driver |
| `simulators/mail/` | `proctor-sim-mail`, an SMTP and IMAP server fake for the mailstub driver |
| `simulators/oidc/` | `proctor-sim-oidc`, an OpenID Connect provider fake for the oidcstub driver |
| `simulators/otel/` | `proctor-sim-otel`, a local OTLP/HTTP receiver for the otel driver |
| `simulators/ses/` | `proctor-sim-ses`, a local SES stand-in for the ses driver |
| `simulators/ws/` | `proctor-sim-ws`, a WebSocket fake for the wsstub driver |
| `scripts/build.sh` | Builds `proctor`, its drivers, the simulators, `proctor-sandbox` and `proctor-spy` |
| `scripts/release.sh`, `.github/workflows/release.yml` | Builds the release archives; drafts a release from a `v*` tag on main |
| `scripts/install.sh`, `scripts/release-install.sh` | The install script's template, which refuses to run; `release.sh` renders it into the release with the version and the archives' checksums |
| `.github/workflows/ci.yml`, `pull-requests.yml`, `workflow-guard.yml` | CI and pull request checks |
| `.github/workflows/proctor.yml` | The [self-check](development.md#self-check) in authoritative mode |
| `.github/rulesets/` | The branch and tag rulesets the owner applies on GitHub |
| `.go-arch-lint.yml`, `scripts/check-arch.sh` | Which packages may import which; `internal/model`, `internal/expr`, `internal/transcript` and `internal/strictyaml` stay free of file, process and network access |
| `examples/environment/` | An [environment](guides/environments.md) whose scripts are plain shell: a local AWS emulator and a stand-in service, on one or two instances |
| `examples/github/` | The reference GitHub workflow and CODEOWNERS file |
| `examples/github/env/`, `examples/github/environments/` | An example disposable environment for the workflow, whose `up` and `down` scripts authoritative mode runs from the base commit, copied to `proctor/env/` and `proctor/environments/` |
| `examples/sample/` | A sample users API and its `proctor/` folder, checked with official drivers only, run end to end in CI |
| `examples/driver-python/` | A repository driver in one Python file with no dependencies, and a project that runs it on the host and in its pinned `python` image; CI runs it against the sample |
| `proctor/` | Proctor's check of itself with the cli driver, run in CI (see [Self-check](development.md#self-check)) |
| `.claude-plugin/marketplace.json`, `claude-plugin/` | The Claude Code plugin marketplace and its `proctor` plugin: the skill, the `Stop` hook and the Git `pre-push` hook of [Coding agents](guides/agents.md) |
