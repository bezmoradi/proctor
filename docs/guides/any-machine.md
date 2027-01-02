# The same result on every machine

A suite that passes on your machine and fails in the pipeline usually depends on something nobody agreed on: how fast the machine is, which tools it has, or in what order things ran. This page says how to write specifications that don't, how to find the differences before the first push, and how to repair a scenario that fails only sometimes without weakening it.

## Wait for the sign before you act

Before each act, wait for something that shows the application is ready for it: an observing step with `eventually`. An answer on the screen isn't enough when work goes on behind it, such as a save that has yet to finish. A fast machine finishes it before the next step, and a slow one refuses the next act.

```yaml
- id: import
  do: http.request
  identity: admin
  with: { method: POST, path: /imports, body: { name: "books-${run.id}" } }
  expect:
    equal: { $.status: 202 }
  save: { import_id: $.body.id }
- id: import-finished
  do: http.request
  identity: admin
  with: { method: GET, path: "/imports/${import_id}" }
  eventually: { within: 30s, every: 200ms }
  expect:
    equal: { $.status: 200, $.body.state: finished, $.body.name: "books-${run.id}" }
```

If the application shows no such sign, say so to the people who own it, since its users can't see it either. Don't put a pause in its place.

The opposite case is an act that must land while something is still running, such as a second import that has to be refused. Make the work long enough through its input, such as many records, or a setting the application already has, and first wait for the sign that it runs. Never count on the next step being quick enough.

## Pause only when time is the behavior

`wait` is for time the application itself measures, such as a rate limit's window, a debounce or the gap between two key presses ([Pacing and repeating a step](specifications.md#pacing-and-repeating-a-step)). A step that pauses and then looks once guesses how long the work takes, and `proctor validate` names each one in a `Note:` line ([What validate notes](../reference/cli.md#what-validate-notes)).

## Give windows room for a loaded machine

An `eventually` ends at the first sample that passes, so a long `within` costs nothing when the application is fast. Size it for the slowest machine that runs the suite while other work runs beside it, not for yours. When the agreed behavior includes a limit, such as "within 2 seconds", use that limit, and expect the scenario to fail on a machine that can't keep it. The same goes for a step's `timeout`: it guards against a call that hangs, and isn't a claim about speed.

## Before "this must not happen", wait until it could have

A check that nothing was sent, written, deleted or shown passes at once when it runs before the application got that far. First wait for a sign that the moment has passed, such as the job's `finished`, the worker's queue at zero, or a later record that is handled after the one in question. Then check with `consistently`, for as long as a late effect could take. This holds for screens, files and requests as much as for messages.

## Don't let a measured number decide

A time or a CPU figure, such as `$.duration_ms` or `$.cpu_user_ms`, measures the machine along with the application. Claim one only when a limit was agreed, with room for the slowest machine. To show that something didn't wait, claim an order instead: that the answer came while the job was still `running`. Give the step that starts the job a `timeout` longer than the job takes: an application that does wait then answers late and fails the claim, where a shorter one ends the step as ERROR `timeout`, which says nothing about the behavior ([Step timeouts](specifications.md#step-timeouts)).

A command that leaves a process behind in the background, holding its output, ends when the command itself does, and what the process writes later isn't in the fact ([CLI checks](../reference/drivers/programs.md#cli-checks)). Have the process write to a file, and wait for the file.

## Compare your machine with the pipeline

While you adopt Proctor, write down how the two differ, and remove each difference you can. The `Platform:` line of a run, and `provenance.platform` in its report, name the system, the processor and the CPUs.

| Difference | What goes wrong | What to do |
|---|---|---|
| System and tools | macOS, BusyBox and GNU versions of `sed`, `date`, `stat` or `ps` take other options and print other text | run the application's commands in the image the pipeline uses, with the cli driver's [`container`](../reference/drivers/programs.md#commands-in-a-container), and keep the environment scripts to POSIX `sh` |
| What a cli command reports | a command in a container gives no `signal`, CPU time or memory, and another exit code after a signal | claim what both give; `validate` names the other claims |
| Protocol and host name | `http://127.0.0.1` on one side, `https://` and a service name on the other: cookies, redirects and links change | give both the same scheme and host, and never write the address in a specification |
| Temporary path | a longer or shorter `TMPDIR` wraps a line of output elsewhere, or passes the length limit of a socket's path | don't claim text that holds the path; keep sockets under a short one |
| CPUs and other work | everything takes longer, and in another order | the rules above, and a slowed run, below |
| File permissions on Docker Desktop for Mac | in a folder shared with the Mac, a container could still write to a folder with mode `555`, so a scenario about a read-only file fails there and passes on Linux | keep such files in a named volume or in the image, not in a shared folder |
| SQLite on Docker Desktop for Mac | the locks an application in a container takes on its database file don't reach the driver on the Mac, so a read can end as ERROR `query_error`, and passes on Linux | see [Sharing the file](../reference/drivers/databases.md#sharing-the-file), or check the same state through the application |

Then give the project one command that runs the suite on your machine the way the pipeline does, and use it before each push. With authoritative mode, that is [`proctor run --authoritative --rehearse`](ci-github.md#rehearsing-a-run) with the image the pipeline tests. Without it, use the same image and the same `--instances` as the pipeline. A green run straight on the host says little about the pipeline.

## Run it once slowed down

Before you call a suite done, run it once with something slowed down on purpose, and read every failure: each one is a scenario that relied on speed, or a bug that only a slow machine shows.

- **The application:** give its container less CPU, such as `docker update --cpus 0.2 <container>` while `proctor env up` keeps the environment there, then `proctor run --reuse-instance <n>`. An application that mostly waits barely notices that, so make its own work take longer instead, through its input or a setting it has.
- **What it calls:** give a simulator's route a `delay` ([HTTP simulator](../reference/drivers/fakes.md#http-simulator)).
- **A program it starts:** put a script of the same name before it on the application's `PATH`, which sleeps a second or two and then runs the real one.
- **A command on this machine:** have `up` write a script such as this one outside the checkout, and name it in the binding as the cli driver's [`wrapper`](../reference/drivers/programs.md#cli-checks), so each command is stopped most of the time and work for the processor takes several times as long:

  ```sh
  #!/bin/sh
  (while kill -STOP $$; do sleep 0.19; kill -CONT $$; sleep 0.01; done) </dev/null >/dev/null 2>&1 &
  exec "$@"
  ```

- **A file that never answers:** have `up` make a named pipe with `mkfifo` where the application expects the file. Nothing writes to it, so opening it waits without end, as on a network folder that has gone. A whole folder that never answers needs a mount of its own, which Proctor doesn't make.

Undo it afterwards: a slowed copy of the environment isn't part of the suite.

## Repair without weakening

A scenario that depends on timing may be repaired. What matters is whether it still checks everything it did:

- **A repair:** add a step that waits for the right sign, or replace a pause with `eventually` on that sign. Everything claimed before is still claimed. So is it when an act that must answer before its work ends gets a `timeout` longer than the work, [so that waiting fails the claim](#dont-let-a-measured-number-decide).
- **A weakening:** a longer window, or an `eventually` around a read that must hold at once, so the scenario passes although the application got slower than agreed or answers wrongly at first.

`proctor diff` can't tell the two apart, so it lists an added or longer `eventually` as `time_check_changed` or `wait_longer`, and an added or longer `timeout` as `step_timeout_longer`, either way. Keep the change, say in the pull request which sign the step now waits for and why the old one was too early, or what the longer `timeout` lets the scenario catch, and leave the decision to the code owner. A pause you remove is listed with the other changes, not as a weakening.

## When it fails only in the pipeline

Look for the cause in the whole suite, not only in the scenario that failed. An earlier scenario may have left data, a process or a fake's fault behind, or have used up the machine. The report names what each instance ran and in which order, so run that order again on your machine ([Repeat what one instance ran](parallel-instances.md#repeat-what-one-instance-ran)), then look for the same mistake in the other scenarios.
