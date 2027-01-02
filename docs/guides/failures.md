# Reading a failed run

A run that didn't pass tells you what to look at, in order. Work through these steps and stop at the first one that explains the failure. The application is wrong until shown otherwise: change the specifications only when the agreed behavior itself changed.

## 1. Read the first line and the exit code

An authoritative run that didn't pass starts its output with what happened:

| First line | What to do |
|---|---|
| `APPROVAL NEEDED:` | No scenario ran, so nothing says the application failed. A code owner approves the head it names, and the job runs again with `--approved-head` ([When the base's environment is broken](ci-github.md#when-the-bases-environment-is-broken), INT-23). When it says that other findings would stop the run too, fix those first |
| `NOTHING RAN:` | No scenario ran. Fix what the `INTEGRITY`, `INVALID` or `ERROR` lines, or the environment's, name |
| `SCENARIOS FAILED:` | The application didn't do what the specifications say. Go on to step 2 |
| `EVERY SCENARIO PASSED:` | Only the environment's `down` script failed. Read its log, fix it, and stop what it left behind |
| `NO SCENARIO FAILED:` | An error or a violation kept the run from passing, though no scenario failed |

`report verdict` says the same on its `REJECTED` line.

The `RESULT` line, the last, ends with the exit code ([Exit codes](../reference/reports.md#exit-codes)):

- **3 or 4:** an input is wrong or can't be trusted: a configuration or specification that doesn't validate (3), or an integrity violation (4), such as an unlisted specification (INT-05). In almost every case nothing was sent to the application, and each scenario is NOT_RUN. The `INVALID` or `INTEGRITY` lines above `RESULT` name the rule and the file; look the rule up in [Rules](../reference/rules.md), fix the input and run again. `proctor validate` finds the same without starting anything.
- **2:** the check couldn't be completed: the environment didn't start or become ready, a driver failed or timed out, or a scenario errored. Nothing shows the application is wrong yet. Look where it happened:
  - a failed `prepare`, `up` or `down` script prints its log's path and last 20 lines, scrubbed; the logs stay in the instance's folder under `$TMPDIR/proctor-instances/<name>/`, which the report names as `instances.runs[].logs` ([Logs, numbers and what is left running](environments.md#logs-numbers-and-what-is-left-running));
  - `Readiness:` names the target that didn't report ready, and every scenario is NOT_RUN `environment_not_ready`;
  - a driver's own messages are in the report's `drivers[].stderr`, with the programs it was running and its goroutine stacks when an official driver didn't answer in time, and a driver that stopped and was started again is named at the end of the output and in `drivers[].restarts` ([Step timeouts](specifications.md#step-timeouts));
  - a `received` or otel `spans` step, or another step that asks a simulator, that timed out says how far its request got, and whether a second request was answered: when it wasn't, the whole simulator stood still, as on a computer with too much to do, and the scenario isn't at fault (feature `fake.silence`).
- **1:** a scenario FAILed: the application didn't do what the specification says. Go on to step 2.

## 2. Find the first failing step

Read each scenario's first step that failed or errored, not its last. A step after a failure can fail only because of it: a step not sent is NOT_RUN `earlier_step_failed`, and an observation that was still sent after a skipped act is marked `(after a skipped act)` (`after_skipped_act` in the report), so its result, a pass included, may come from the act that didn't run. Distrust it until the first failure is explained. So that a failed scenario ends soon, an `eventually`, `consistently` or `never` step after a skipped act takes one sample instead of its whole window, also when it waits for an earlier act that did run, and its message or `notice` says so.

`proctor run --brief` prints only that first step for each scenario that didn't pass, with its first failed assertion ([Brief run output](../reference/cli.md#brief-run-output)):

```sh
proctor run --brief --report /tmp/report.json
```

```text
PROCTOR FAIL: USR-001 step read: equal $.body.role: value differs: expected "admin", got "user"
RESULT: FAILED: 1 failed, 0 errors, 0 not run, 5 passed of 6 scenarios (exit 1, local, non-authoritative)
```

`proctor run --brief` prints one line for each scenario that didn't pass ([Brief run output](../reference/cli.md#brief-run-output)). From a saved report, `proctor report show USR-001 FILE` prints that scenario's steps as the run did, with `cause: <step> failed first: <claim>` on a FAIL: the step is `first_failure` in the report, and the claim is that step's first assertion that didn't pass, or its message when none failed or for `secret_sent_to_fake`, whose message starts with how far the read reached, on one line of at most 400 characters, as `--brief` prints it, such as `cause: read failed first: equal $.body.role: value differs: expected "admin", got "user"`, and on an ERROR `cause: <step> errored first (cause <cause>): <claim or message>` for its first step that errored, such as `cause: slow errored first (cause timeout): GET /slow: request failed: …`. A `proctor run` without `--brief` prints the same line above the scenario's steps. While the run goes on, stderr has a shorter one under the scenario's progress line, such as `cause: read failed first: equal $.body.role`, so a long run, or one that is killed, has already said what failed (feature `progress.cause`). It holds no value: a later scenario can still show that one is secret, and what is printed can't be taken back.

## 3. Read what came back

Under the failing step:

- each assertion that didn't pass, with what was expected and what came back, and for a long or structured value its `differences`: where the two part, at most 10 lines ([Assertions](../reference/reports.md#assertions));
- the step's `message`, when the assertions don't say it all, such as how many samples an `eventually` took before its window closed;
- the request and the response, in the report's `evidence` (`request_excerpt`, `response_excerpt`), and for a failed `equal` on `$.status` the response's `error` and `message`.

The report shows the first 4 KB of an answer. The whole answer is in the run's log, which the last line on stderr names after a local run that didn't pass, with what else happened and when: each step, each wait and how busy the computer was ([The log of a run](../reference/cli.md#the-log-of-a-run)):

```sh
jq 'select(.scenario == "USR-001" and .msg == "step answer")' ~/.proctor/logs/20270104T091502.118Z-run-5f0c2ab91e44.jsonl
```

A value shown as `[redacted]` is a credential, a secret or a field with a sensitive name, and the line says which and why. Proctor never shows it; compare it on the application's side.

A scenario can also fail with no failing step: on its application log (`app_logs`, with each unexpected line), its approved transcript or log (`transcript_changed`, `log_changed`, with a diff), or an environment invariant it broke (`left_state_behind`). The reason names which ([Results and reasons](../reference/reports.md#results-and-reasons)).

## 4. Decide what is wrong

One of three:

- **The application:** it did something the specification doesn't allow. Fix the application, and leave `proctor/` alone.
- **The environment:** the run's setting, not the application, made it fail: an emulator that wasn't ready, leftover data, a port in use. Fix the environment scripts or the binding. A failure that needs `eventually` to pass is a claim about the application's timing; add one only when the agreed behavior is eventual, never to hide a race ([Repair without weakening](any-machine.md#repair-without-weakening)). For a failure only the pipeline shows, see [When it fails only in the pipeline](any-machine.md#when-it-fails-only-in-the-pipeline).
- **The agreed specification:** the behavior people agreed on changed, so the specification is out of date. Only this case changes `proctor/`, and every such change shows in `proctor diff`, weakenings first, for a code owner to approve ([Coding agents](agents.md#when-a-weakening-is-meant)).

## 5. Run it again once

```sh
proctor run --rerun-failed /tmp/report.json --report /tmp/report-2.json
```

runs only what didn't pass in that report, reported as partial ([Commands](../reference/cli.md#commands)). Run it once to tell a lasting failure from a passing accident, not until it passes: a scenario that fails only sometimes is a race or a leak, in the application or the environment, and is worth an issue of its own. In CI a re-run that passes replaces the failure in the merge check ([What it doesn't guarantee](../security-model.md#what-it-doesnt-guarantee)), so find the cause instead.

After you change a text the application shows, run every specification that quotes it:

```sh
proctor run --brief --only "$(grep -rlF 'Saved to disk' proctor/specs | paste -sd, -)"
```

`grep` reads the files as they are written, so it misses a text a specification breaks over several lines. Search for a few words of it then.

To see whether a scenario fails only sometimes, and how often, repeat it on one start of the environment:

```sh
proctor run --only USR-001 --repeat 20 --instances 1 --report /tmp/repeat.json
```

```text
PROCTOR FAIL: USR-001 [round 7] step read: equal $.status: value differs: expected 200, got 503
Repeated: in 20 rounds, USR-001: 1 failed of 20
```

Every round runs, and the scenario counts once, with its worst result: one round that fails fails the run (exit 1), however many pass. Each round has its own [`${run.id}`](../reference/specifications.md#the-run-id), and a table its own setup. All rounds use the same instance, so data one round leaves is there for the next, and a failure can come from that. Without `--instances 1`, a run with more than one instance shares the rounds out, so a scenario can run beside itself, which finds other failures.

Each run that failed leaves its log in `~/.proctor/logs/`. When the cause of a rare failure isn't in it, compare it with the log of a run that passed, which `--log always` keeps.

A passing run that relied on sampling says so under `RESULT` ([Passes that relied on sampling](../reference/reports.md#passes-that-relied-on-sampling)).

## 6. Write the issue

When the failure is real and you can't fix it now, an issue that someone else can act on holds:

- the run ID (`Run ID:`), the tested commit (`provenance.commit` locally, `provenance.tested_commit` in CI) and Proctor's version (`proctor version`);
- the scenario and step IDs, and the line `run --brief` prints for them, or `report show`'s output;
- what was expected and what came back, as the report shows them, with secrets still `[redacted]`;
- the report itself (`--report`), which holds no secret Proctor knows, but does hold what the application answered: read it before you attach it;
- the part of the run's log that shows the failure, after reading it too: it holds whole answers.
