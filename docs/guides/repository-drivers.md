# Repository drivers

A driver doesn't have to ship with Proctor. Keep its source in a protected folder, build it in the job, and pin the program in `proctor.yaml`:

```yaml
drivers:
  k8s:
    program: proctor/drivers/k8s/bin/proctor-driver-k8s
    sha256:
      linux/amd64: <64 hex digits>
      darwin/arm64: <64 hex digits>
    operations: { pods: observe, events: observe }
    policy: { namespaces: [payments] }
```

- `program` takes the place of `official`; a driver has exactly one of them (exit 3, INT-12). It is a clean path from the repository root to a file named `proctor-driver-<name>`.
- `sha256` maps `<GOOS>/<GOARCH>` to the program's checksum as `shasum -a 256` prints it, and [`proctor drivers pin`](#pinning) writes it. `operations` lists every operation of the driver as `act`, `observe` or `compute`; `by_args` isn't accepted.
- Keep the source in `proctor/drivers/<name>/` (`go.mod`, `go.sum`, `cmd/proctor-driver-<name>/`) with `bin/` in its `.gitignore`, and the program at `proctor/drivers/<name>/bin/proctor-driver-<name>`. The folder is a Go module of its own, so `go build ./...` in the repository skips it, but a tool that walks files, such as an architecture, lint or SAST check, finds it: exclude `proctor/drivers/` in that tool's configuration.

## Pinning

`proctor drivers pin [NAME…]` builds each repository driver, or each one named, from its source folder (the folder above the program's `bin/`) once for every platform its `sha256` lists, writes the checksums there, and installs the build for this machine's platform at `program`. For a new driver, list the platforms first, such as `sha256: { linux/amd64: "", darwin/arm64: "" }`. Each build runs the command the reference workflow runs, in a clean environment that keeps only `PATH` and `HOME`:

```sh
GOWORK=off GOTOOLCHAIN=go1.27.4 CGO_ENABLED=0 GOFLAGS=-mod=readonly GOOS=linux GOARCH=amd64 \
  go build -trimpath -buildvcs=false -o bin/proctor-driver-<name> ./cmd/proctor-driver-<name>
```

with `-mod=vendor` instead when the folder has `vendor/modules.txt`. Leave `GOAMD64` and `GOARM64` unset, set no `-ldflags -X`, and keep the driver's version a constant in its source. The build is then the same byte for byte on every machine, so a Mac computes the `linux/amd64` pin the job gets.

A pin says which program may run, so pinning never trusts a program that is already built: `pin` reads only the source and `proctor.yaml`, and changes nothing in `proctor.yaml` but the `sha256` values. `proctor diff` lists each changed pin as `driver_program_changed`, which a code owner reviews with the driver's source. `pin` is refused when `CI` or `GITHUB_ACTIONS` is set (exit 3), since a pin a job writes would accept whatever source the job checked out. `pin --check` builds and compares instead, writes nothing, and exits 4 (INT-17) when a pin doesn't match its build, so a job can check that every platform's pin still matches the source. An authoritative run never uses the tested commit's pins (see [In authoritative mode](#in-authoritative-mode)). The [Command reference](../reference/cli.md#commands) lists its exit codes.

## What Proctor refuses

Proctor refuses:

- a program whose folder isn't under the protected root or a `protected_paths` entry ending in `/`, a symbolic link on the program's path, a program that isn't a regular file, and one over 256 MiB (exit 4, INT-21); a missing program exits 2;
- a program whose checksum differs from its pin for this platform, in every mode (exit 4, INT-17); without a pin for this platform a local run goes ahead with origin `unpinned`, and an authoritative run refuses it (exit 4, INT-17);
- a program that Git tracks, in a commit for `integrity`, `validate --commit` and authoritative runs, and in the index for `validate` (with `--commit` too), `run`, `approve`, `mutate` and `drivers pin` (exit 4, INT-21). Paths are compared ignoring ASCII case, so any tracked file in the program's folder or a submodule at that folder or above counts;
- a driver built for another protocol version than this `proctor`'s, when it starts (exit 3, INT-24; see [Protocol versions](#protocol-versions));
- a driver whose `hello` doesn't list exactly the operations in `operations`, with the same kinds (exit 3, INT-21);
- a driver that answers `no_state_change` for a step, which only official drivers may (exit 3, INT-21), so every act on a repository driver needs a state check;
- a driver that answers `outside_application` for a step, which only official drivers may (exit 3, INT-21), so an invariant on a repository driver keeps its `app_logs` waits;
- a driver that answers `shows` for a step that acts (exit 3, INT-21), since `shows` says what a read shows;
- a driver that answers `timeout_ms` for a step that isn't positive or comes without `timeout_from` (exit 3, EXE-01).

No repository driver starts while an INT-12 or INT-21 finding stands.

A repository driver runs as Proctor's user, with that user's files and network. The pin proves which program runs, not what it may do, so review its source as you would the application's. Proctor gives it only `PATH`, `HOME` and `TMPDIR`, and on a timeout, a failure or close stops it: on Unix with every process still in its process group, so a process that leaves the group keeps running; on other systems only the driver itself. The cli driver's commands run as Proctor's user too (see [CLI checks](../reference/drivers.md#cli-checks)). Proctor runs a private copy of the program from a new folder under `TMPDIR`, which must allow running programs, and removes it afterwards.

### In authoritative mode

An authoritative run uses the base commit's driver, never the tested commit's, except one whose only change moves it to this release's protocol module ([Protocol versions](#protocol-versions)): it takes the driver's `program`, `sha256` and `operations` from the base's `proctor.yaml`, so its program must match the base's pin. When the tested commit changes the driver's entry or a file in its source folder (the folder above the program's folder, `proctor/drivers/<name>/` in the layout above), the report lists it in `trust.repository_drivers_from_base`. A repository driver the base doesn't have isn't started: it is listed in `trust.repository_drivers_not_in_base`, and every scenario that uses it is NOT_RUN `driver_not_in_base` (exit 2), so the run can't pass. A driver change takes effect once merged, so merge it before the specifications that need it. The reference workflow builds the drivers from the base tree, outside the checkout, with the command above, and passes that folder as `--driver-programs`, so a program that doesn't match the base's pin means the pin on the base branch is wrong; correct it there with `proctor drivers pin`.

## Writing a driver

The protocol is the Go module `github.com/bezmoradi/proctor/protocol`, which needs Go 1.27.4 or later. Each Proctor release tags it `protocol/vX.Y.Z` with its own version; require the version of the release you run:

```sh
go get github.com/bezmoradi/proctor/protocol@v0.8.0
```

Rebuild the driver when you upgrade Proctor, since another release's module may speak another [protocol version](#protocol-versions). A `replace` to a folder outside the driver's repository makes a program no one else can rebuild, so require the module by version. To build without downloading modules, run `go mod vendor` in the driver's folder: `pin` and the reference workflow then build with `-mod=vendor`, and the vendored code is protected and reviewed with the rest.

To start, copy [`protocol/cmd/proctor-driver-example/`](../../protocol/cmd/proctor-driver-example/main.go), a driver with one `observe` operation; the [sample's kafka driver](../../examples/sample/README.md) is a larger one. `protocol.Serve` answers Proctor's JSON-RPC messages on stdin and stdout, and sends `os.Stdout` to stderr, so log to stderr: the report's `drivers[].stderr` keeps it, and when the driver stops before it answers, the message shows its `panic:` line or last line ([Step timeouts](specifications.md#step-timeouts)). Proctor sends, in this order:

| Message | The driver | Go method |
|---|---|---|
| `hello` | names itself and lists its operations and schemas | `Hello` |
| `configure` | takes the policy, the binding's connection and the secrets it names, and lists its policy entries | `Configure`, then `PolicyEntries` |
| `validate` | describes one step, before anything runs: once for each step, and for each `expect_one_of` entry | `Validate` |
| `ready` | says whether its target answers; `lasting` ends the wait at once | `Ready` |
| `prove` | checks its guarantees, such as a read-only connection, each `proven`, `unproven` or `failed`; a failed one stops the run before any scenario (`trust_violation`) | `Prove` |
| `call` | runs one step, once for each sample | `Call` |
| `close` | closes a handle the driver returned | `Close` |
| `shutdown` | stops; `Serve` returns, and the program must exit within 2 s: Proctor then kills it, and on Unix its process group. A driver that didn't answer, didn't exit in time or exited with an error gets a `WARNING` line saying so near the end of the terminal output of `run` and `validate`, naming the driver and, on [instances](parallel-instances.md), its instance, an entry in the report's `drivers[].shutdown_problems`, and a `proctor:` line at the end of its `drivers[].stderr`; the result and the exit code don't change (feature `report.shutdown_problems`) | |

`proctor validate` without `--binding` sends `configure` with a `null` connection and no secrets, and then only `validate`, so check the policy then and leave the connection alone.

### Protocol versions

The module's `protocol.Version` names the protocol it speaks, now 2, and every change to a message changes it. Proctor and a driver decode each other's messages strictly, so they work together only on the same version. `hello` carries it both ways: Proctor sends its version, `protocol.Serve` refuses a `hello` with another one before it reads the rest, and the driver answers with its own in `protocol`. A driver that speaks another version, or doesn't say which, is refused when it starts, before any step: by `validate`, with or without `--binding`, `run`, an authoritative one included, and `mutate` (exit 3, INT-24; exit 2 for an official driver from another release). `integrity` and `proctor diff` start no driver, so they don't check it, and neither does `validate` while it starts no repository driver, such as while an INT-12 or INT-21 finding stands or the program is missing. The message names the driver, both versions and what to do:

```text
INVALID   driver k8s: program proctor/drivers/k8s/bin/proctor-driver-k8s speaks protocol 1, and this proctor (0.8.0) speaks protocol 2, so Proctor can't use it; rebuild it against this proctor's protocol module: in proctor/drivers/k8s, run go get github.com/bezmoradi/proctor/protocol@v0.8.0, then run proctor drivers pin k8s (INT-24)
```

A `proctor` built from source between releases has no published module to name, so its message asks for a `replace` to the `protocol` folder of the source it was built from instead: use one only to try the driver, and require the release's version before you merge. A driver that speaks a newer version than this `proctor` needs the release it was built for, or a rebuild against this one's module.

An authoritative run starts the base commit's driver ([In authoritative mode](#in-authoritative-mode)), which speaks the old version in the pull request that moves the workflow to a release with another protocol version. So a driver whose source folder changes only `go.mod`, with the one line requiring `github.com/bezmoradi/proctor/protocol` moving to this `proctor`'s release version, and `go.sum` lines of that module, runs from the tested commit's build in `--upgrade-programs DIR`, with the tested commit's pins, and the report lists it in `trust.repository_drivers_protocol_upgrade`: its code is the base's, and the module is the published release, which Go checks against `go.sum` and the checksum database. A `replace`, any other change in the folder, a vendored driver, a `proctor` built between releases, or a run without `--upgrade-programs` starts the base's driver, which INT-24 refuses (exit 3) until the change merges. The [reference workflow](../../examples/github/proctor.yml) builds such drivers into `$RUNNER_TEMP/upgrade-drivers` (feature `drivers.protocol_upgrade`).

A driver written without `protocol.Serve` answers `hello` with `protocol`, and refuses a `hello` whose `protocol` isn't its own with an error of code `-32602` whose message is `the core speaks protocol <N>; this driver speaks protocol <M>`, which Proctor reads for the driver's version. The `protocol` field of `hello` and that message are the same in every version.

### Operations

`hello` lists each operation:

| Field | Meaning |
|---|---|
| `name`, `kind` | the operation's name, and `act`, `observe` or `compute`, for one that only calculates a value from its arguments and the clock and reaches no system ([Compute](../concepts.md#acts-observations-and-state-checks)); a `compute` operation has `credential: none` and no `opens_handle`, `uses_handle`, `accumulates` or `data`, and its `validate` answers no `destructive`, `fixed_target`, `targets`, `exact_targets`, `shows`, `shows_entries`, `state_check` or `no_state_change` (INT-21) (`by_args` is for official drivers) |
| `args_schema` | the JSON Schema of the step's `with`; without one, a step can't have `with` |
| `fact_schema` | the JSON Schema of the fact `call` returns; Proctor checks every fact against it, and validation checks the paths a step's expectations name against it |
| `credential` | `none`, `optional` or `required`: whether the step names an `identity`, whose credential the call gets |
| `opens_handle`, `uses_handle`, `handle_optional` | see [Handles](#handles) |
| `accumulates` | an `observe` operation whose fact only grows, with or without a handle, so TIME-14 applies to it; on a handle, it counts as an act's state check only when the handle opened before the act or with it, or its opening operation has `starts_source` ([State checks across drivers](../reference/specifications.md#state-checks-across-drivers)) |
| `starts_source` | an `act` operation with `opens_handle` that starts what later sends on its handle, such as a program, so that what arrives there comes after the step and starts from the state earlier acts left: an `accumulates` read on the handle then counts as the state check of an act before the opening step too; leave it out for a subscription or a connection to something already running, which can't see what it sent before. Proctor fails `hello` when any other operation has it, and older Proctor versions fail `hello` on it (feature `exe07.started_handle`) |
| `escape` | argument paths whose references are escaped as `path_segment` when they are filled in |
| `redact` | fact paths whose values the report hides. Here and in `scan`, `[*]` stands for every element of a list, so `$.sessions[*].authorization` hides `authorization` in each element of `sessions`; it doesn't stand for an object's members, which the object's path covers, and older Proctor versions fail `hello` on it (feature `redaction.wildcard`). Expectations, claims and `save` refuse `[*]` ([Paths](../reference/specifications.md#paths)) |
| `data` | argument paths holding data an act sends to the application, which FIX-05 checks |
| `files` | argument paths naming a file in the protected root, which Proctor reads and hashes before the run and sends with the call (`files`) |
| `scan` | fact paths, with `[*]` as in `redact`, whose text Proctor searches for known credentials and secrets after every sample (`secret_in_telemetry`, see [Telemetry](../reference/drivers.md#telemetry)); one that doesn't parse stops the run (exit 2). When the path reaches into a list, such as `$.records[*]` or `$.records[*].body`, and the first list element it passes through, here `$.records[3]`, is an object with a number `seq`, what it matches there is searched only in the first scenario or table case that reads it, and again when it changes, as [Telemetry](../reference/drivers.md#telemetry) describes; otherwise, as under `$.records` itself or in an element without `seq`, every read is searched |
| `secret_args` | argument paths that take a declared secret, with what lies below them: `${secret.<name>}` there reaches `call` in the clear, and the report hides it; validation refuses one anywhere else (exit 3, AUTH-07). Older Proctor versions fail `hello` on this field (feature `drivers.secret_args`) |

A schema is an object or `true` or `false`. It may use `type` (`object`, `array`, `string`, `integer`, `number`, `boolean`, `null`, or a list of them), `properties`, `required`, `additionalProperties`, `items`, `enum`, `minimum`, `maximum`, `pattern` (a Go regular expression), `minLength` and `maxLength` (in characters), `minItems` and `maxItems`, and the annotations `title`, `description`, `default`, `examples`, `$schema`, `$id` and `$comment`. Any other keyword fails `hello` (exit 2). The module's `schema` package checks a value the same way (`schema.Check`). Against a step's `with`, a value that is a whole `${...}` reference passes any schema, `minLength` and `maxLength` don't apply to text holding a reference, and `pattern` is matched against the text as written.

### Policy entries

A policy reaches `configure` as written in `proctor.yaml`, with only `${instance.name}` and `${instance.index}` filled in. List a policy entry (`key`, `rule`, `use`) for each grant in it that a step relies on, such as each namespace a read may name, from `PolicyEntries`. A step names the entries it relies on in `uses` or `shows_entries`, and validation reports an entry no step names under the entry's `rule` (exit 3), so a grant no step needs can't wait unnoticed for a step added later.

### What a driver gets

`validate` gets the step's `with` as written, with its `${...}` references and `$${` escapes, and `call` gets it with both replaced; read references with the module's `refs` package (`refs.Names`, `refs.NamesIn`, `refs.Template`), which knows the [escape](../reference/specifications.md#references-and-tables). `refs.RunScoped` is true for `${run.id}` and a `${uuid.<label>}`, the references that make a value the run's own, and `refs.Computed` for those Proctor makes itself (`${time...}`, `${hmac...}` and `${uuid...}`), which a driver accepts wherever it accepts a saved value. `refs.RefuseFill(add, "$.with", p.Args, "a <name> step")` reports each `${fill(N)}` in `with`, which only the http, ws and browser drivers take, as HTTP-02 through your `add(rule, path, format, args...)`; a driver that walks references itself has `refs.IsFill`, `refs.FillRefusal` and `refs.SecretRefusal("<name>")`, the formats the official drivers report with, each taking the reference's name and the place it stands. For a step without `with`, both get `{}` when `args_schema` refuses `null` and accepts an object, and `null` otherwise.

Before `validate`, Proctor checks `with` against `args_schema` and reports what doesn't match as EXE-01, then sends the step anyway. A driver needn't check the schema again; to skip the rest of its checks on a step that doesn't match, check quietly and return no problems:

```go
if len(schema.Check(argsSchema, p.Args, schema.AllowRefs)) > 0 {
    return r, nil
}
```

A problem the driver reports in the same words as an EXE-01 one, at the same place (`schema.Check`'s message with no `path`, or the message after its `$…:` at `path` `$.with…`), is dropped, so it isn't reported twice. Give each problem a `rule` of the driver's own, such as `K8S-01`, or a Proctor rule it enforces, such as FIX-03 for a read in setup, and a `path` into the step, such as `$.with.namespace` or `$.do`.

`validate` also gets `identity`, `variant`, `expect` (the step's expectations), `setup` (true for a step in `setup`, `cleanup` or `teardown`), `save` and `files`. `call` also gets `credential` (`identity`, `variant`, `scheme`, which is `bearer` or `header`, and `value`), `handle`, `open`, `deadline_ms`, which is also the deadline of `Call`'s context, and `files`.

### What validate answers

The targets, `shows`, `destructive` and state checks a driver reports aren't in `proctor.yaml`, so review its source for them.

| Field | What Proctor does with it | What it refuses |
|---|---|---|
| `kind` | only for a `by_args` operation, which a repository driver can't have | |
| `problems` | each is INVALID under its `rule` (exit 3) | |
| `targets` | what the step reads or changes, such as `pod/{}`, with each reference written `{}` (`refs.Template(s, "{}")`). A later read on the driver counts as an act's state check when one of its targets is one of the act's, or above or below it in `/` segments, and a [relation](../reference/specifications.md#state-checks-across-drivers) names targets | an act with no target gets no state check on its driver (EXE-07) |
| `exact_targets` | the targets as written, references kept, such as `pod/${run.id}`. An act whose exact targets hold no `${run.id}`, [`${uuid.<label>}`](../reference/specifications.md#uuids) or saved value has a fixed target; an earlier read guards a destructive act (EXE-09) when one of their exact targets is the other's, or above or below it. Proctor doesn't fall back to `targets`, which write each reference as `{}` and may name a whole that the act changes only part of, such as a table for a delete of one item, so report them on every step that has a target | a read without them guards no act, and an act without them is guarded by no read, unless the read's `shows` names the act's target; EXE-09's message names the step that lacks them |
| `fixed_target` | the act changes something fixed whatever its arguments, such as a whole namespace | |
| `destructive` | the act deletes or overwrites | a destructive act on a fixed target with no guard (EXE-09) |
| `state_check` | `false` when the read's expected outcome doesn't show state, such as an error answer; the read then checks and guards no act | |
| `uses` | the keys of the policy entries the step relies on | a key `configure` didn't list (exit 2) |
| `shows`, `shows_entries` | on a read: the targets of acts on this driver that it also shows, though they aren't its own, and for each one the key of the policy entry that says so | `shows` for an act (exit 3, INT-21); a shown target without an entry in `shows_entries`, an entry for a target `shows` doesn't list, and a key `configure` didn't list (exit 2) |
| `timeout_ms`, `timeout_from` | a limit the policy sets on the call (see [Timeouts](#timeouts)) | one that isn't positive or comes without `timeout_from` (EXE-01) |
| `refs` | nothing: Proctor finds the references in `with` itself | |

### Handles

An operation with `opens_handle` makes something later steps use, such as a session or a subscription: the step names it with `as`, the call's `open` is true, and the call returns `handle`, an id of the driver's choosing. One with `uses_handle` works on a handle: the step names it with `on`, and the call's `handle` is that id. Without `handle_optional`, `as` and `on` are required (HND-05, HND-06); with it a step may leave them out, and the call's `open` is then false and its `handle` empty, so return a handle only when `open` is true. Proctor closes every handle at the end of the scenario, the last opened first, and lists each in the scenario's `handles` with its close result: `closed`; `failed`, when `close` answered an error, didn't answer within the call timeout, or found the driver stopped, such as one that crashed after the scenario's last step; or `gone`, when the driver had stopped before, such as while Proctor closed another of the scenario's handles, so close wasn't sent and nothing confirms the handle closed. A `failed` or `gone` close turns a passing scenario into ERROR (`handle_close_failed`, feature `report.handle_close_gone` for `gone`), since what the handle holds may still be open or running: the scenario's `message` names each such handle, its driver and the step that opened it, and the terminal prints a `close` line for each. A failing scenario stays FAIL. In a table, a row whose handle didn't close counts as a row that didn't pass, as one with a failed step does, so a guard in it doesn't prove a fixed target for a later row's cleanup or for the teardown ([Cleanup](specifications.md#cleanup), feature `cleanup.guard_handle_closes`); the last row's handles close after the teardown, which can still use what they hold, so they count for neither. So answer `close` with an error only when you couldn't release what the handle holds, not because the other side had already closed it.

### Timeouts

A driver whose policy limits how long a call may run answers `timeout_ms` for the step, with `timeout_from` naming the setting, such as `command build's timeout`. That limit becomes the deadline of a step without a `timeout` of its own, and validation refuses a step `timeout` longer than it, or the limit when it is longer than `time_limits.max_call` for a step without one (exit 3, TIME-13), as for a [cli command's `timeout`](../reference/drivers.md#cli-checks).

### A driver that serves

A driver may itself be a server the application calls, such as a fake of a service the application depends on. Start listening in `configure` when the connection isn't `null`, and stop in `shutdown`. Each environment instance has its own drivers. A driver that overran its deadline or crashed is started again before the next scenario (see [Step timeouts](specifications.md#step-timeouts)) and starts empty, so keep what must outlive a restart, such as the requests it received, outside its process.
