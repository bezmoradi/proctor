# Architecture

`proctor` is one Go program. It reads the protected inputs, checks them, and runs each step through a driver: a separate program it starts and speaks to with JSON-RPC 2.0 over the driver's stdin and stdout ([Driver protocol](reference/driver-protocol.md)). Drivers send every step's requests and queries. [Security model](security-model.md) lists what `proctor` itself contacts, under "What leaves the machine".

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

In local mode, `commands` runs the environment's scripts (`lifecycle`), one runner for each instance at once, and merges their results into one report. `proctor env` runs the same scripts for an instance that stays up between runs, and an authoritative run runs the base commit's, copied from its Git objects. In authoritative mode, `commands` also verifies the job's identity and asks GitHub for CODEOWNERS errors (`github`), reads the inputs from the tested commit (`gitrepo`), and lists the protected changes against the base (`protdiff`), before any driver starts.

## Packages

`.go-arch-lint.yml` lists which package may import which, and `scripts/check-arch.sh` enforces it in CI, together with the rule that `internal/model`, `internal/expr`, `internal/transcript` and `internal/strictyaml`, with the packages of `protocol/` they use, touch no files, processes or network, and that no driver, simulator or package of `protocol/` imports another of Proctor's modules but `protocol/`.

| Package | Responsibility |
|---|---|
| `cmd/proctor`, `internal/commands` | The command line: flags, modes, terminal output, reports, the update check |
| `internal/model` | The types of `proctor.yaml`, the manifest, specifications, tables and bindings |
| `internal/strictyaml` | Strict YAML decoding: unknown and duplicate keys, anchors, aliases and tags are refused, as are a value that isn't text and empty text where a key takes text, each problem in a file with its own line |
| `internal/expr` | Fact paths and `${...}` references |
| `internal/integrity` | Loading the protected inputs from the working tree or a commit, validation, integrity checks and `requires` |
| `internal/runner` | Starting the drivers, readiness and proofs, running fixtures, scenarios, tables, cleanup and invariants, matching expectations, scrubbing |
| `internal/transcript`, `internal/applogs` | Approved transcripts, and reading, checking and approving application logs |
| `internal/protdiff` | The semantic diff of protected changes and weakenings |
| `internal/gitrepo`, `internal/github` | Reading Git objects; GitHub's OIDC token and CODEOWNERS API |
| `internal/toolpath` | In authoritative mode, the `PATH` Proctor searches and gives drivers and environment scripts, with the checkout's and the binding's `programs` folders taken off it, and the check that `git`, `docker`, `ps` and repository drivers come from outside them (MODE-09) |
| `internal/parallel` | Work on several cores, as many pieces at once as Go may use cores, and passing its first panic on to the caller |
| `internal/lifecycle` | [Environment scripts](guides/environments.md) and their `PROCTOR_ENV_FILE`, instance slots, the queue order of the files instances take, the limits on the time and the processor time of a program, the computer's free memory, which decides how many instances and proof workers start, and its load, which goes into the log, and the lock on log files |
| `internal/runlog` | The [log of a run](reference/cli.md#the-log-of-a-run): its lines, its size limit, and taking a secret out of what is already written; `internal/commands` decides where it is and whether it stays |
| `internal/workcopy` | The copy of the working tree that `mutate` and `discover` run in, and its environment scripts brought up and down |
| `internal/mutate`, `internal/mutreport` | Mutation runs and the HTML report |
| `internal/proof` | [Proofs](reference/proofs.md): the steps a function is translated into, which know no language and no solver, the rules, the questions to ask, the inputs to compare the formulas with the real function on, and the verdicts, with the ports for a language reader, a solver and a runner of the real function |
| `internal/golang`, `internal/smt` | The reader that translates a Go function, with the functions of its module it calls, into those steps, which hold only named numbers and truth values, and parses the rules, and the runner that builds the package with `go test -c` and calls the compiled function in a process of its own, through `internal/golang/harness`, the source of the package built into that program, together with a copy of each function that reports the values it calculates on the way; the solver that asks Z3, a separate program |
| `internal/discover` | [Discovery](guides/discovery.md): generating table rows from a campaign's domains, running and judging them, shrinking, replaying and promoting counterexamples |

## Repository layout

| Path | Contents |
|---|---|
| `cmd/proctor`, `internal/` | The CLI |
| `cmd/proctor-driver-golang/` | A driver that answers `translate` and `run` of the [language form](reference/language-programs.md) with `internal/golang`, so that the self-check proves the same Go rules with and without the form and compares the results. `scripts/build.sh` builds it, and no release ships it |
| `cmd/proctor-spy/` | `proctor-spy`, which records how the application starts another program ([Watching a subprocess](reference/drivers/fakes.md#programs-the-application-starts)) |
| `drivers/<name>/` | The official drivers, one Go module each (`browser`, `cassandra`, `cli`, `compose`, `desktop`, `docker`, `dynamodb`, `fake`, `fs`, `grpc`, `http`, `kafka`, `lambda`, `mcp`, `mongodb`, `mysql`, `otel`, `postgres`, `rabbitmq`, `redis`, `sqlite`, `sqs`, `totp`, `ws`) |
| `drivers/cli/cmd/proctor-sandbox/`, `drivers/cli/sandbox/` | `proctor-sandbox`, which runs a cli command in a locked-down container, and its options, which the cli driver reads too to prove `sandbox` ([proctor-sandbox](reference/drivers/programs.md#proctor-sandbox)) |
| `protocol/` | The Go module `github.com/bezmoradi/proctor/protocol`, Proctor's own implementation of the [driver protocol](reference/driver-protocol.md), shared by `proctor` and the official drivers and not offered to drivers outside this repository, which implement the protocol themselves ([Writing a driver](guides/repository-drivers.md#writing-a-driver)); `protocol/simprobe/` is the `not_a_sim` probe the drivers of an application share ([Simulators standing in for the application](reference/drivers/fakes.md#simulators-standing-in-for-the-application)); `protocol/fakerec/` is the scope, filter and answer of a fake's read, which the simulators and the fake driver share ([Reading what a fake received](reference/drivers/fakes.md#reading-what-a-fake-received)); `protocol/onejson/` reads a text as one JSON value and finds a key given twice and a `Content-Type` that claims JSON, for the drivers and the simulators; `protocol/redact/` holds what every fake hides in what it keeps, the headers, fields and known secrets a driver hides in its evidence, and the text `[redacted]`; `protocol/refs/` reads the `${…}` references of a step and the forms of a fill and of a secret among them; `protocol/dbtimeout/` holds the time a database driver gives a step; `protocol/requestpath/` checks the path a step of the browser or ws driver asks for; `protocol/cmd/proctor-driver-testops/` is a driver with test operations (`echo`, `fail`, `sleep`, `open`, `poke`, `die`) that no release ships |
| `simulators/` | One Go module: `proctor-sim`, run as `proctor-sim MODE`, with a package per mode: `http`, `ws`, `grpc`, `oidc`, `mail`, `ses` and `mcp`, which the fake driver reads, and `otel`, the OTLP/HTTP receiver the otel driver reads ([The simulator program](reference/drivers/fakes.md#the-simulator-program)) |
| `scripts/build.sh` | Builds `proctor`, its drivers, the simulators, `proctor-sandbox` and `proctor-spy`, the Linux simulators and `proctor-spy` for containers, and `proctor-driver-golang` for the self-check |
| `scripts/place-z3.sh` | Puts the Z3 a built `proctor` pins beside it, for the self-check |
| `scripts/release.sh`, `scripts/check-patch-release.sh`, `.github/workflows/release.yml` | Builds the release archives; refuses a patch release that holds a pull request not labelled `not-breaking`; drafts a release from a `v*` tag on main |
| `scripts/install.sh`, `scripts/release-install.sh` | The install script's template, which refuses to run; `release.sh` renders it into the release with the version and the archives' checksums |
| `.github/workflows/ci.yml`, `pull-requests.yml`, `workflow-guard.yml` | CI and pull request checks |
| `.github/workflows/proctor.yml` | The [self-check](development.md#self-check) in authoritative mode |
| `.github/rulesets/` | The branch and tag rulesets the owner applies on GitHub |
| `.go-arch-lint.yml`, `scripts/check-arch.sh` | Which packages may import which; `internal/model`, `internal/expr`, `internal/transcript` and `internal/strictyaml` stay free of file, process and network access |
| `examples/drivers/` | Suites that run the official drivers no example application uses against real servers, simulators, a desktop session and a local registry, with the failures and refused proofs each must report |
| `examples/environment/` | An [environment](guides/environments.md) whose scripts are plain shell: a local AWS emulator and a stand-in service, on one or two instances |
| `examples/github/` | The reference GitHub workflows, CODEOWNERS file and disposable environment, laid out as a repository's root, with a small notes API and its `proctor/` folder that CI runs the workflow's steps against |
| `examples/sample/` | A sample users API and its `proctor/` folder, checked with official drivers only, run end to end in CI |
| `examples/driver-python/` | A repository driver in one Python file with no dependencies, and a project that runs it on the host and in its pinned `python` image; CI runs it against the sample |
| `examples/language-python/` | A [language program](reference/language-programs.md) for Python in one file with no dependencies, with its specifications and proofs, which CI runs |
| `proctor/` | Proctor's check of itself with the cli driver, run in CI (see [Self-check](development.md#self-check)) |
| `.claude-plugin/marketplace.json`, `agent-plugin/` | The Claude Code plugin marketplace and its `proctor` plugin: the skill, which is also built into `proctor` for `proctor skill install`, the weakening hook (on `Stop`, and on `SessionStart` after a compaction) and the Git `pre-push` hook of [Coding agents](guides/agents.md) |
