# Concepts

Proctor's words, and the model behind its checks. Each term links to the page that has the details.

## The agreement and who may change it

- **Specification:** a YAML file under `proctor/` holding a suite of scenarios and tables. The manifest lists every specification, and an unlisted YAML file there is refused (INT-05) by `validate`, `run`, `mutate` and `discover` before anything starts, so a scenario can't be dropped by leaving it out.
- **Protected inputs:** the files whose change changes what Proctor checks: everything under the folder holding `proctor.yaml` (`proctor/` by default), `.github/`, `.gitattributes`, `.gitmodules`, `.lfsconfig`, CODEOWNERS, and any `protected_paths`. CODEOWNERS makes a person approve each change to them; Proctor finds and lists the changes, and approves nothing.
- **Weakening:** a protected change after which the checks catch less, such as a removed assertion, an added waiver, a longer wait or a step moved into setup. `proctor diff` lists weakenings first, and lists every added step with what it asserts. See [`proctor diff`](reference/diff.md).

## Drivers, fakes and simulators

```text
Proctor -> driver -> your application -> simulator
```

Each arrow points from the one that calls to the one that answers. Proctor's driver calls your application, and your application calls a simulator as if it were the real service.

- **Driver:** a program on Proctor's side that runs one kind of step, such as `http`, `postgres` or `browser`: it acts on the application or looks at something. **Official drivers** ship with Proctor, and `proctor` refuses one whose checksum it doesn't hold (INT-17). A **repository driver** lives in your repository, in any language that speaks the [driver protocol](reference/driver-protocol.md); an authoritative run starts the base commit's source, in a runtime image `proctor.yaml` pins by digest or on the CI machine (see [Repository drivers](guides/repository-drivers.md)).
- **Fake:** anything that stands in for a service the application calls, such as a payment provider, so no test reaches the real one. The application starts the conversation; the fake answers and records what it got. There are three kinds: a simulator, a [fake you write yourself](reference/drivers/fakes.md#fakes-you-write), and [`proctor-spy`](reference/drivers/fakes.md#programs-the-application-starts), which stands in front of a program the application starts and records each run. A local emulator, such as one for DynamoDB, stands in for a service too, but the driver of that service reads it.
- **Simulator:** a fake that comes with Proctor, one for each kind of service, such as `proctor-sim http` or `proctor-sim mail`. Names and the programs' messages shorten the word to `sim`, as in `sim_target`. `proctor-sim otel` is a receiver, not a fake: the application only exports its telemetry to it.
- **`fake` driver:** how Proctor looks into a fake. Like every driver it is on Proctor's side: it reads what the fake recorded, and can change how a simulator answers for one scenario (see [Fakes](reference/drivers/fakes.md)).

## Scenarios and steps

- **Scenario:** one behavior, as a list of steps that run in order. A **table** is many scenarios from one step, or a list of steps, and a list of rows.
- **Step:** one call to a driver. It names the operation in `do`, the identity it acts as, the arguments in `with`, what the answer must hold in `expect`, and the values it saves for later steps with `save`.
- **Phases:** a step is setup, verification or cleanup. **Setup** prepares through the application and must also be exercised by a verification step, or have its state checked by one (FIX-08). **Verification** steps are the checks. **Cleanup** acts after the steps whatever happened, to free what the scenario created (see [Cleanup](guides/specifications.md#cleanup)); a table's **teardown** acts once, after its last row, to free what its setup created.
- **Fact:** what a driver returns for a step, such as an http response's `status`, `headers` and `body`. Expectations are claims on paths in the fact (`$.body.id`), checked by **matchers** such as `equal`, `absent` and `none` (see [Matchers](reference/specifications.md#matchers)).
- **`${run.id}`:** a value unique to each scenario in each run, such as `3f9c0a1b2d4e-BAS-004`. A value a scenario writes and later matches must hold it, or be read by a step whose inputs hold it (FIX-05), so one run can't pass on what another run left. Reach it only through `${run.id}`: its form, and how tables, fixtures and instances share or change it, are in [The run id](reference/specifications.md#the-run-id).
- **Sampling:** a step that observes can wait for its expectations (`eventually`), or must keep them for a while (`consistently`) or never meet them (`never`). Samples can't see a change between them, and a passing `consistently` or `never` step says so (TIME-05).
- **Pacing and repetition:** a step can pause before it is sent (`wait`), which checks nothing, or be sent a set number of times (`repeat`), with each repetition's answer, or only the last, judged (see [Pacing and repeating a step](guides/specifications.md#pacing-and-repeating-a-step)).

## Acts, observations and state checks

- **Act and observe:** each driver operation either acts (changes something, such as a POST) or observes (reads, such as a GET or a database query). An act can't be sampled (TIME-11).
- **Compute:** an operation that only calculates a value from its arguments and the clock, such as a one-time code from a shared secret ([`totp`](reference/drivers/totp.md)), and reaches no system: it has no target, changes nothing and reads nothing. A compute step needs no expectation (EXE-03), may stand in setup without a verification step that exercises it (FIX-08), and is never the state check of an act (EXE-07) nor the read that FIX-05 or EXE-09 looks for, since it shows nothing about the application; its fact can still be saved and expected on. It can't be sampled (TIME-11), stand in cleanup or teardown, where nothing could use its value (EXE-14), or be an invariant (INV-01). After a step fails, a later compute step is NOT_RUN `earlier_step_failed`, like an act, but doesn't make a later step `after_skipped_act`.
- **State check:** a later read that shows what an act changed. Every act needs one (EXE-07), because a status code alone shows only that the application answered: a step that changes state must be followed by a read of the same target, or of a target a declared relation says it shows, that is [tied to the act](reference/specifications.md#reads-tied-to-the-act), such as by `${run.id}` or a value the act sent or saved, so what an earlier run left can't pass it. `waive: { EXE-07: <reason> }` waives it in writing.
- **Destructive act and guard:** a DELETE, PUT, PATCH or declared destructive POST on a **fixed target**, one whose path or body holds neither `${run.id}`, a [`${uuid.<label>}`](reference/specifications.md#uuids) nor a saved value, could destroy data that isn't the run's. It needs an earlier read of that target, its **guard**, or a written waiver (EXE-09).
- **Waiver:** a written reason that turns one rule off for one step, such as `waive: { EXE-07: <reason> }`. Only EXE-07, EXE-09, FIX-05 and HTTP-09 can be waived, and `proctor diff` lists each added waiver as a weakening.

## Policies, bindings and identities

- **Policy:** a driver's settings in `proctor.yaml`, such as the http driver's declared reads or the docker driver's scope. It is a protected input, so widening it shows in `proctor diff`.
- **Binding:** where the application runs and which credentials to use, kept apart from the specifications: base URLs, socket paths, and the names of environment variables that hold tokens. One agreement can run against several environments, each with its own binding. In local mode the environment's `up` script writes it; in authoritative mode the trusted workflow does, or the base commit's `up`.
- **Identity:** a user or client a step acts as. `proctor.yaml` declares identities; the binding says which environment variable holds each one's token. A **minted** identity's token is instead one a step of the scenario, or a [fixture](guides/specifications.md#fixtures) step for every scenario, obtains, such as from a sign-in ([Credentials a step obtains](reference/specifications.md#credentials-a-step-obtains)). A **variant** is another credential for the same identity, such as an expired token, sent with `variant: <name>`; one listed under `variants` must be refused with 401 or 403 (AUTH-06), and one under `accepted_variants` needn't be.

## Modes

- **Local mode:** for development. `proctor run` starts the application with the scripts under `environment` and runs the working tree's specifications against it, on one or several **instances**, copies of the environment that each instance's number keeps apart (see [Parallel instances](guides/parallel-instances.md)). Its result is never authoritative.
- **Authoritative mode:** for the trusted CI job. `proctor run --authoritative` reads every protected input from the tested commit, compares it with the base, verifies the job's identity, and refuses to run while any of its checks fails. See [Authoritative mode](guides/ci-github.md) and the [Security model](security-model.md).
- **Rehearsal:** `proctor run --authoritative --rehearse` runs authoritative mode's checks and scenarios on your machine, without the ones only GitHub can answer. Its result says `rehearsal, non-authoritative` and no verdict accepts it. See [Rehearsing a run](guides/ci-github.md#rehearsing-a-run).

## Evidence beyond assertions

- **Approved transcript and approved log:** a scenario's whole story, or its log, that a person read and approved; later runs must match it byte for byte. They add checks and replace none (see [Approved transcripts and logs](guides/approvals.md)).
- **Environment invariant:** a read-only check that must hold before the first scenario and after each one, so a scenario that leaves state behind is the one blamed (see [Environment invariants](guides/specifications.md#environment-invariants)).
- **Mutant:** a declared defect in the application. A mutant is killed when a scenario fails against it; one that survives shows a behavior the specifications don't check (see [Mutation testing](guides/mutation-testing.md)).
