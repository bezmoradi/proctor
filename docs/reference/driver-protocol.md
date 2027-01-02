# Driver protocol

A driver is a program that speaks this protocol on its stdin and stdout, in any language. Proctor only reads its answers, so this page is all a driver must do; [Repository drivers](../guides/repository-drivers.md) says how to declare, run and pin one. [`examples/driver-python/`](../../examples/driver-python/proctor/drivers/status/driver.py) is a driver in one Python file with no dependencies. A driver that translates functions for [`proctor prove`](proofs.md) has two operations that [Language programs](language-programs.md) describes; the method `prove` below has nothing to do with them.

## Transport

Proctor starts the driver, writes requests to its stdin and reads answers from its stdout:

- **Messages:** each is one JSON object in UTF-8 on one line, ended by `\n` (a `\r` before it is ignored), at most 16 MiB without the line end. Write nothing else to stdout, and flush after each answer.
- **stderr** is the driver's log. The report keeps its last 64 KiB in `drivers[].stderr`, and when the driver stops before it answers, the message shows its last line, such as a `panic:` line ([Step timeouts](../guides/specifications.md#step-timeouts)).
- **Working folder and environment:** a repository driver's `command` runs in its folder, `drivers/<name>/` beside `proctor.yaml`, with only `PATH`, `HOME`, `TMPDIR` and Docker's variables ([A command on this machine](../guides/repository-drivers.md#a-command-on-this-machine)); in its image, the same folder, read-only, with `HOME` and `TMPDIR` of its own ([The container](../guides/repository-drivers.md#the-container)). Secrets come only in `configure`.
- **Ending:** answer `shutdown`, then exit within 2 s, or 10 s for a driver in its image, and exit when stdin ends, at once and in the middle of a call too: stdin ends early when Proctor itself was killed, and an official driver then stops what the call was doing. A driver whose answer Proctor can't use has 200 ms after its stdin ends to say why on stderr and exit. After that, and after `shutdown`, Proctor kills the driver, with every process still in its process group on Unix, or removes its container. On Unix the driver runs in a session of its own, with no controlling terminal, so a program it starts can't open `/dev/tty` unless it runs on a pseudo-terminal of its own, as under `script`. A driver that didn't answer, didn't exit in time or exited with an error gets a `WARNING` line near the end of the terminal output of `run` and `validate`, naming the driver and, on [instances](../guides/parallel-instances.md), its instance, an entry in the report's `drivers[].shutdown_problems`, and a `proctor:` line at the end of its `drivers[].stderr`; the result and the exit code don't change (feature `report.shutdown_problems`).

## Requests and answers

Messages are JSON-RPC 2.0 without notifications or batches. Proctor sends a request, `{"jsonrpc": "2.0", "id": <integer>, "method": "<method>", "params": {...}}`, and waits for its answer before it sends the next. The answer has exactly the members `jsonrpc` (`"2.0"`), `id` (the request's) and one of `result` and `error`:

```json
{"jsonrpc": "2.0", "id": 4, "result": {"fact": {"status": 200}, "evidence": {"summary": "GET /readyz: 200", "duration_ms": 3}}}
{"jsonrpc": "2.0", "id": 5, "error": {"code": 1, "message": "GET /readyz: connection refused", "data": {"cause": "unreachable", "lasting": false}}}
```

Proctor decodes each result strictly: a member this page doesn't list, a wrong type or anything after the JSON value fails the call. A member left out takes its empty value.

An `error` has:

| Member | Meaning |
|---|---|
| `code` | `1` for a failed operation; `-32600` for a request the driver can't read, `-32601` for an unknown method and `-32602` for params it refuses, such as another protocol version (see [Versions](#versions)) |
| `message` | what went wrong, shown in the report |
| `data.cause` | one of `unreachable`, `timeout`, `unreadable_response`, `response_too_large`, `invalid_request`, `query_error`, `unsupported_result`, `driver_failed` and `not_configured`; an error of `call` makes the step ERROR with this `cause`, and any other value becomes `driver_failed` |
| `data.lasting` | on an error of `ready`, `true` ends the wait for readiness at once, for a problem waiting won't fix |

## Messages

Proctor sends, in this order:

| Method | Params | The driver answers |
|---|---|---|
| `hello` | `protocol`, the version Proctor speaks, and `core_version`, Proctor's own | `name`, `version` (the driver's), `protocol`, `operations` (see [Operations](#operations)), `policy_schema` and `connection_schema` (JSON Schemas Proctor checks the policy and the binding's connection against) |
| `configure` | `policy`, as `proctor.yaml` gives it; `connection`, the binding's `drivers.<name>`, or `null` for `proctor validate` without `--reuse-instance`; `secrets`, the secrets it names | `entries`, required: its [policy entries](#policy-entries), `[]` when it has none |
| `validate` | one step, before anything runs: once for each step, and for each `expect_one_of` entry (see [What a driver gets](#what-a-driver-gets)) | the step's description (see [What validate answers](#what-validate-answers)) |
| `ready` | none | `ready`, `detail` and `lasting`: whether its target answers, and `lasting` to end the wait at once |
| `prove` | none | `proofs`, each with `name`, `status` (`proven`, `unproven` or `failed`) and `detail`; a failed one stops the run before any scenario (`trust_violation`) |
| `call` | one step, once for each sample: `op`, `args`, `credential`, `handle`, `open`, `deadline_ms` and `files`, and for `http.burst` alone `identities` and `handles` | `fact`, which must match the operation's `fact_schema`, `evidence` (`summary`, `request_excerpt`, `response_excerpt`, `duration_ms`) and `handle` |
| `close` | `handle`, a handle the driver returned (see [Handles](#handles)) | `{}` |
| `shutdown` | none | `{}`, then it exits within 2 s |

A proof's `name` says what it proves, in lower-case letters, digits and `_`, starting with a letter, at most 64, such as `read_only` or `sandbox`, and the same for every connection and run, so a pipeline can name it to [`report verdict`](../guides/ci-github.md#the-verdict), which rejects every proof that isn't proven unless `--allow-unproven NAME` allows it, and requires one with `--proof NAME`; a name in another form can't be given there. Put what varies, such as the connection it is about, the rule it applies and what was found, in `detail`. A driver with several connections answers one proof of the same name for each, and the verdict then needs every one of them proven. Proctor copies `name` into the report as it is, without checking its form.

`validate` params are `op`, `args`, `identity`, `variant`, `expect`, `setup`, `save` and `files`. After `configure` with a `null` connection, Proctor sends a driver that has a `connection_schema` only `validate`: check the policy then and leave the connection alone. A driver whose `connection_schema` is `null` always gets `null`, and every method. `ready`, `prove`, `call` and `close` may answer `not_configured` before `configure`. Each instance of the environment has its own drivers, and a driver that overran its deadline or crashed is started again before the next scenario, from `hello`.

## Versions

The protocol's version is 4. Every change to a message changes it, and Proctor and a driver work together only on the same version, since each decodes the other's messages strictly. `hello` carries it both ways: Proctor sends its version in `protocol`, and the driver answers with its own in `protocol`. A driver that gets another version than its own refuses `hello` with an error of code `-32602` whose message is exactly

```text
the core speaks protocol <N>; this driver speaks protocol <M>
```

which Proctor reads for the driver's version. The `protocol` member of `hello` and that message are the same in every version. A driver may speak several versions, answering `hello` with the one Proctor sent; that lets it work on both sides of an upgrade ([Protocol upgrades](../guides/repository-drivers.md#protocol-upgrades)).

A driver that speaks another version, or doesn't say which, is refused when it starts, before any step: by `validate`, with or without `--reuse-instance`, `run`, an authoritative one included, `mutate` and `drivers pin` (exit 3, INT-24; exit 2 for an official driver from another release). `proctor diff` starts no driver, so it doesn't check it, and neither does `validate` while it starts no repository driver, such as while an INT-12 or INT-21 finding stands. The message names the driver, both versions and what to do:

```text
INVALID   driver k8s: its command python3 driver.py speaks protocol 3, and this proctor (0.32.1) speaks protocol 4, so Proctor can't use it; update the driver in proctor/drivers/k8s to protocol 4, as Proctor's docs/reference/driver-protocol.md describes (INT-24)
```

## Operations

`hello` lists each operation:

| Field | Meaning |
|---|---|
| `name`, `kind` | the operation's name, and `act`, `observe` or `compute`, for one that only calculates a value from its arguments and the clock and reaches no system ([Compute](../concepts.md#acts-observations-and-state-checks)); a `compute` operation has `credential: none` and no `opens_handle`, `uses_handle`, `accumulates` or `data`, and its `validate` answers no `destructive`, `fixed_target`, `targets`, `exact_targets`, `shows`, `shows_entries`, `state_check`, `no_state_change` or `changes` (INT-21) (`by_args` is for official drivers) |
| `args_schema` | the JSON Schema of the step's `with`; without one, a step can't have `with` |
| `fact_schema` | the JSON Schema of the fact `call` returns; Proctor checks every fact against it, and validation checks the paths a step's expectations name against it |
| `credential` | `none`, `optional` or `required`: whether the step names an `identity`, whose credential the call gets |
| `opens_handle`, `uses_handle`, `handle_optional` | see [Handles](#handles) |
| `accumulates` | an `observe` operation whose fact is made only of what has arrived, with or without a handle, such as the frames a stream sent or the screen a program drew, so it starts empty and TIME-14 applies to it; on a handle, its fact holds only what has arrived on the handle since it opened, and it counts as an act's state check only when the handle opened before the act or with it, or its opening operation has `starts_source` ([State checks across drivers](specifications.md#state-checks-across-drivers)); opened at or before the act, it is also [tied to the act](specifications.md#reads-tied-to-the-act), so leave it out for a read on a handle that returns stored state, such as a query on a connection |
| `starts_source` | an `act` operation with `opens_handle` that starts what later sends on its handle, such as a program, so that what arrives there comes after the step and starts from the state earlier acts left: an `accumulates` read on the handle then counts as the state check of an act before the opening step too; leave it out for a subscription or a connection to something already running, which can't see what it sent before. Proctor fails `hello` when any other operation has it (feature `exe07.started_handle`) |
| `escape` | argument paths whose references are escaped as `path_segment` when they are filled in, with `[*]` as in `redact` |
| `redact` | fact paths whose values the report hides. Here and in `scan`, `[*]` stands for every element of a list, so `$.sessions[*].authorization` hides `authorization` in each element of `sessions`; it doesn't stand for an object's members, which the object's path covers (feature `redaction.wildcard`). Expectations, claims and `save` refuse `[*]` ([Paths](specifications.md#paths)) |
| `data` | argument paths holding data an act sends to the application, which FIX-05 checks, with `[*]` as in `redact` |
| `files` | argument paths naming a file in the protected root, which Proctor reads and hashes before the run and sends with the call (`files`) |
| `scan` | fact paths, with `[*]` as in `redact`, whose text Proctor searches for known credentials and secrets after every sample (`secret_in_telemetry`, see [Telemetry](drivers/telemetry.md)); one that doesn't parse stops the run (exit 2). When the path reaches into a list, such as `$.records[*]` or `$.records[*].body`, and the first list element it passes through, here `$.records[3]`, is an object with a number `seq`, what it matches there is searched only in the first scenario or table case that reads it, and again when it changes, as [Telemetry](drivers/telemetry.md) describes; otherwise, as under `$.records` itself or in an element without `seq`, every read is searched |
| `secret_args` | argument paths that take a declared secret, with what lies below them: `${secret.<name>}` there reaches `call` in the clear, and the report hides it; validation refuses one anywhere else (exit 3, AUTH-07). Feature `drivers.secret_args` |

A schema is an object or `true` or `false`. It may use `type` (`object`, `array`, `string`, `integer`, `number`, `boolean`, `null`, or a list of them), `properties`, `required`, `additionalProperties`, `items`, `enum`, `minimum`, `maximum`, `pattern` (a Go regular expression), `minLength` and `maxLength` (in characters), `minItems` and `maxItems`, and the annotations `title`, `description`, `default`, `examples`, `$schema`, `$id` and `$comment`. Any other keyword fails `hello` (exit 2). Against a step's `with`, a value that is a whole `${...}` reference passes any schema, `minLength` and `maxLength` don't apply to text holding a reference, and `pattern` is matched against the text as written.

## Policy entries

A policy reaches `configure` as written in `proctor.yaml`, with only `${instance.name}` and `${instance.index}` filled in. List a policy entry (`key`, `rule`, `use`) for each grant in it that a step relies on, such as each namespace a read may name, in `configure`'s answer. A step names the entries it relies on in `uses` or `shows_entries`, and validation reports an entry no step names under the entry's `rule` (exit 3), so a grant no step needs can't wait unnoticed for a step added later.

## What a driver gets

`validate` gets the step's `with` as written, with its `${...}` references and `$${` escapes, and `call` gets it with both replaced. A reference is `${` followed by its name and `}`; right before `{`, each `$$` stands for one `$`, and an odd `$` left over starts a reference, so `$${x}` is the text `${x}` ([References](specifications.md#references-and-tables)). A driver that reports targets writes each reference in them as `{}` (see [What validate answers](#what-validate-answers)). A value is the run's own when it holds `${run.id}`, a `${uuid.<label>}` or a saved value; Proctor makes `${time...}`, `${hmac...}` and `${uuid...}` itself, so accept them wherever you accept a saved value. `${fill(N)}` is taken only by the official drivers and arguments [References](specifications.md#references-and-tables) lists, so refuse it in `with`. For a step without `with`, both get `{}` when `args_schema` refuses `null` and accepts an object, and `null` otherwise.

Before `validate`, Proctor checks `with` against `args_schema` and reports what doesn't match as EXE-01, then sends the step anyway. A driver needn't check the schema again, and may answer no problems for a step that doesn't match it. A problem the driver reports in the same words as one of those EXE-01 findings, at the same place, is dropped, so it isn't reported twice: the schema check's whole line, such as `$.replicas: expected integer, got string`, with no `path`, or its text after the `$…:` and a space, here `expected integer, got string`, with `path` `$.with.replicas`. Give each problem a `rule` of the driver's own, such as `K8S-01`, or a Proctor rule it enforces, such as FIX-03 for a read in setup, and a `path` into the step, such as `$.with.namespace` or `$.do`.

`validate` also gets `identity`, `variant`, `expect` (the step's expectations), `setup` (true for a step in `setup`, `cleanup` or `teardown`), `save` and `files`. `call` also gets `credential` (`identity`, `variant`, `scheme`, which is `bearer` or `header`, and `value`), `handle`, `open`, `deadline_ms`, the time left for the call, and `files`.

One operation sends for several identities in one call: the official `http.burst`, whose [copies](drivers/apis.md#requests-at-once) may name their own. Its `call` also gets `identities`, an object from each identity a copy names to its credential, or `null` for one of type `none`, and `handles`, an object from each name a copy's `on` gives to the handle's id. `credential` and `handle` stay the step's own. A repository driver never gets `identities` or `handles`.

## What validate answers

The targets, `shows`, `destructive` and state checks a driver reports aren't in `proctor.yaml`, so review its source for them.

| Field | What Proctor does with it | What it refuses |
|---|---|---|
| `kind` | only for a `by_args` operation, which a repository driver can't have | |
| `problems` | each is INVALID under its `rule` (exit 3) | |
| `targets` | what the step reads or changes, such as `pod/{}`, with each reference written `{}`. A later read on the driver counts as an act's state check when one of its targets is one of the act's, or above or below it in `/` segments, and a [relation](specifications.md#state-checks-across-drivers) names targets | an act with no target gets no state check on its driver (EXE-07) |
| `exact_targets` | the targets as written, references kept, such as `pod/${run.id}`. An act whose exact targets hold no `${run.id}`, [`${uuid.<label>}`](specifications.md#uuids) or saved value has a fixed target; an earlier read guards a destructive act (EXE-09) when one of their exact targets is the other's, or above or below it, or, on another driver, when a relation names one of the act's exact targets with each reference as `{}` ([Guards across drivers](specifications.md#guards-across-drivers)). Proctor doesn't fall back to `targets`, which write each reference as `{}` and may name a whole that the act changes only part of, such as a table for a delete of one item, so report them on every step that has a target | a read without them guards no act, and an act without them is guarded by no read, unless the read's `shows` names the act's target; EXE-09's message names the step that lacks them |
| `fixed_target` | the act changes something fixed whatever its arguments, such as a whole namespace | |
| `destructive` | the act deletes or overwrites | a destructive act on a fixed target with no guard (EXE-09) |
| `changes` | on an act that changes several things in one call: one entry for each, with its own `destructive`, `fixed_target`, `targets` and `exact_targets`. Each entry needs its own guard (EXE-09) and its own state check (EXE-07). Without `changes`, one guard and one state check are enough for the whole step | `changes` beside a `destructive`, `fixed_target`, `targets` or `exact_targets` of the answer itself, and on a step that doesn't act (exit 2) |
| `state_check` | `false` when the read's expected outcome doesn't show state, such as an error answer; the read then checks and guards no act | |
| `uses` | the keys of the policy entries the step relies on | a key `configure` didn't list (exit 2) |
| `shows`, `shows_entries` | on a read: the targets of acts on this driver that it also shows, though they aren't its own, and for each one the key of the policy entry that says so | `shows` for an act (exit 3, INT-21); a shown target without an entry in `shows_entries`, an entry for a target `shows` doesn't list, and a key `configure` didn't list (exit 2) |
| `timeout_ms`, `timeout_from` | a limit the policy sets on the call (see [Timeouts](#timeouts)) | one that isn't positive or comes without `timeout_from` (EXE-01) |
| `refs` | nothing: Proctor finds the references in `with` itself | |

## Handles

An operation with `opens_handle` makes something later steps use, such as a session or a subscription: the step names it with `as`, the call's `open` is true, and the call returns `handle`, an id of the driver's choosing. One with `uses_handle` works on a handle: the step names it with `on`, and the call's `handle` is that id. Without `handle_optional`, `as` and `on` are required (HND-05, HND-06); with it a step may leave them out, and the call's `open` is then false and its `handle` empty, so return a handle only when `open` is true. Proctor closes every handle at the end of the scenario, the last opened first, and lists each in the scenario's `handles` with its close result: `closed`; `failed`, when `close` answered an error, didn't answer within 11 s, the default call timeout and a second, whatever `time_limits.max_call` says, or found the driver stopped, such as one that crashed after the scenario's last step; or `gone`, when the driver had stopped before, such as while Proctor closed another of the scenario's handles, so close wasn't sent and nothing confirms the handle closed. A `failed` or `gone` close turns a passing scenario into ERROR (`handle_close_failed`, feature `report.handle_close_gone` for `gone`), since what the handle holds may still be open or running: the scenario's `message` names each such handle, its driver and the step that opened it, and the terminal prints a `close` line for each. A failing scenario stays FAIL. In a table, a row whose handle didn't close counts as a row that didn't pass, as one with a failed step does, so a guard in it doesn't prove a fixed target for a later row's cleanup or for the teardown ([Cleanup](../guides/specifications.md#cleanup), feature `cleanup.guard_handle_closes`); the last row's handles close after the teardown, which can still use what they hold, so they count for neither. So answer `close` with an error only when you couldn't release what the handle holds, not because the other side had already closed it, or, with the cause `invalid_request`, when you did release it and the scenario itself was at fault, such as an answer it gave that couldn't be sent: the scenario's `message` then gives yours, and doesn't say that something may still run (feature `report.handle_close_fault`). Each handle that isn't `closed` is a warning in the run's log.

## Timeouts

A driver whose policy limits how long a call may run answers `timeout_ms` for the step, with `timeout_from` naming the setting, such as `command build's timeout`. That limit becomes the deadline of a step without a `timeout` of its own, and validation refuses a step `timeout` longer than it, or the limit when it is longer than `time_limits.max_call` for a step without one (exit 3, TIME-13), as for a [cli command's `timeout`](drivers/programs.md#cli-checks).

## A driver that serves

A driver may itself be a server the application calls, such as a fake of a service the application depends on. Start listening in `configure` when the connection isn't `null`, and stop in `shutdown`. Each environment instance has its own drivers. A driver that overran its deadline or crashed is started again before the next scenario, or after the last row of the table it stopped in (see [Step timeouts](../guides/specifications.md#step-timeouts)) and starts empty, so keep what must outlive a restart, such as the requests it received, outside its process: in a file under `TMPDIR`, which a driver in a container keeps across its restarts in the run, or in a service of the environment.
