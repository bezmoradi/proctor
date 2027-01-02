# Upgrading

Proctor isn't backward compatible: each release series, such as 0.32, reads only projects written for it, and refuses one written for another with INT-22 ([Requirements](install.md#requirements)). This page lists, for each series, what a project must change to move up to it from the series before. To move up several series, make the edits of each series in between, oldest first.

## Every move

- Install the new release, run `proctor validate`, and fix what it reports: it names each old form it refuses, and each feature that needs a later release than `requires.proctor` names.
- Set `requires.proctor` to the new series, such as `"0.32"`.
- In CI, move the series the job installs, `setup-proctor`'s `version` or the variable the workflow gives it, such as `PROCTOR_SERIES`, in the same change ([In CI](install.md#in-ci)). `proctor diff` lists that edit as the weakening `workflow_changed`, since it decides which release judges the pull request: expect it, and say in the pull request that the move needs it. `report verdict --proctor-version` takes the release `setup-proctor` installed, its `version` output, not the series.
- The pull request that moves the series can't pass with the base commit's environment, whose `proctor.yaml` names the old series (ENV-07): it always needs a code owner's approval and `--approved-head` ([When the base's environment is broken](ci-github.md#when-the-bases-environment-is-broken)).
- Approve transcripts and logs again where a step's result or a log line changed ([Approved transcripts and logs](approvals.md)).
- The [driver protocol](../reference/driver-protocol.md) is version 4 since 0.32.0, was version 3 in 0.31 and version 2 from 0.8.0, so a repository driver needs no edit in a series that doesn't say so.

## 0.32 to 0.33

**Run `proctor prove` again when a rule compares two items that are structs**, such as `a[0] == b[0]` or `every(i, 0, len(x), after(x)[i] == x[i])`. Proctor took any two such items as equal, so a proof with `==` between them inside `every` could be PROVEN although the function breaks the rule, and one with `!=` could be BROKEN although it holds. Now every field is compared. A rule that compares items with a field it can't read, such as a fraction, is INVALID: compare the other fields one by one ([Rules](../reference/proofs.md#rules)). `==` between structs in the Go code itself was right.

**Run it again, too, when a rule names a field of a struct whose embedded struct holds a field with the embedded struct's own name**, as in `type S struct { S Inner; X int }` and `type T struct{ S }`. A rule's `t.S.X` then read the field of `Inner`, and a wrong rule about an item of a list could be PROVEN. It now means what it means in Go.

`proctor prove` now translates slices whose items hold slices, such as `[]Rule` with a field `Words []string`, and `[][]int` ([Lists and text](../reference/proofs.md#lists-and-text)), arrays ([Arrays](../reference/proofs.md#arrays)), and a `for` without a condition under a rule at the loop.

`proctor prove` now settles a function whose inputs all take between 2,000 and 50,000 steps, also when it has several parameters; it could say that they take more than 50,000. When an input takes too many, the reason names it and says what to change.

A step's `timeout` now also holds for the `otel` driver, for the `fake` driver and for `kafka.produce`, which gave up after 10 seconds even when the step allowed more. A step without a `timeout` still ends after 10 seconds.

`proctor diff` no longer lists a changed `cli.rpc` or `cli.resize` as `observation_changed`: both act. And an item inserted into a list no longer makes the assertions behind it count as removed or weakened ([Assertions that moved to another index](../reference/diff.md#assertions-that-moved-to-another-index)).

A repository driver that translates functions of another language names the fields of a list's objects that its `items` leave out in the list's new member `unread`, so that no rule compares such objects as if the fields weren't there. The names and aliases of a list's fields must all differ, and none may lie under another ([Lists and text](../reference/language-programs.md#lists-and-text)).

A run no longer waits for the whole `--ready-timeout` when a server's TLS certificate isn't trusted, has expired or names another host: every driver that speaks TLS now ends the wait at once and says what to set, such as `ca_bundle`. An application whose server gets its certificate only after it starts must wait for that in its `up` script.

An official driver that doesn't answer in time while the steps are checked no longer ends the command at once: it is started again and asked once more, and the output says so.

Runs of one project that wait for a free instance number or for another run's `prepare` now go in the order they came. Before, any of them could be next, so one could wait much longer than runs that started after it.

**If `prepare` builds your application into `PROCTOR_SHARED_DIR`, hand the program to `up` through the new `PROCTOR_RUN_DIR`**, a folder of the run's own. Another run of the same checkout can build a newer program in the shared folder while the first run goes on, and its `up` scripts then start that one ([Build only what changed](environments.md#build-only-what-changed)).

A local `proctor run` that chose its number of instances itself may start one more while it runs, when there is room and enough work is left ([How many instances](parallel-instances.md#how-many-instances)). Give it `--instances N` when your `prepare` script makes something for each of `PROCTOR_INSTANCES`, or move that to `up`.

Since 0.33.1, `proctor run --only` and `--rerun-failed` let the drivers check only the selected scenarios and what those need, which starts such a run of a large suite sooner. A mistake that only a driver finds in another scenario, and a policy entry, relation or setup operation that nothing uses, no longer stop it ([Commands](../reference/cli.md#commands)). No project needs an edit, but a script that relied on `run --only` to check the whole suite runs `proctor validate` as well.

`proctor run --brief` now writes a line on stderr now and then that says how far a long run is. Add `--no-progress` when nothing may be written there.

Its `RESULT` line names the reasons of errors and of scenarios that weren't run, such as `1 error (timeout), 0 not run`. A script that reads the counts from that line must allow for the text in brackets, or read the JSON report instead.

An `observe` command in a [container](../reference/drivers/programs.md#commands-in-a-container) whose program, or a file or folder it is given, is a link there now needs a `readlink` that takes `-f` on the container's `PATH`. Without one, the driver isn't ready, or the step is an ERROR, and the message names `readlink`. Install it in the image, such as with `coreutils`, correct the container's `PATH`, or name what the link leads to.

A command in a container that is given no `stdin` now has `/dev/null` as its input, where it had a pipe that ended a moment later. A program there that asks whether its input is a pipe now takes the other way.

A cli driver's policy may declare 500 commands instead of 200.

## 0.31 to 0.32

The [driver protocol](../reference/driver-protocol.md) is now version 4, and Proctor refuses a driver of version 3 (INT-24). In each repository driver, answer `hello` with `protocol` 4 and refuse another number. `close` may now answer the cause `invalid_request`, which Proctor reads as a problem of the project's own files, so a driver that answered it for something else needs another cause ([Handles](../reference/driver-protocol.md#handles)).

A proof of a Go function that writes a whole struct with an array in it, such as `*q = Queue{}`, is now UNKNOWN when a slice the function takes could be a part of that array. It could be PROVEN although the write changes that slice's items. Write the fields one by one, or leave the array out of the struct ([Structs](../reference/proofs.md#structs)).

A proof of a Go function that reads a package-level variable is now UNKNOWN when assembly, a `//go:linkname` or a compiled file names that variable, in the module, also in a folder whose name starts with a dot or behind a link, or in another module the build takes from a folder of yours (`replace`, `go.work`), since any of them can change it. It could be PROVEN although the variable gets another value. Make the variable a constant if nothing changes it, or give the value to the function as a parameter ([Package-level variables](../reference/proofs.md#package-level-variables)).

A rule of a proof that holds more than 1,000 names, numbers and operators is now INVALID. Split it into several rules, which all have to hold ([PRF-03](../reference/rules.md#proofs-prf)).

A scenario whose HTTP simulator couldn't build an answer, such as a `compaction` block for a request that asks for no compaction, is now ERROR FAKE-08, at the next step that reads the simulator or at its end. It could pass although the application got a 500 instead. Give the route an answer that fits the request ([HTTP simulator](../reference/drivers/fakes.md#http-simulator)).

The line for a driver that stopped while its steps were checked now counts invariants and fixture steps too, which had a line each, and no longer counts steps that another copy of the driver had checked.

A JSON answer with bytes that aren't UTF-8 text, or with an escape for half a character, such as `\ud800` without its other half, is no longer read as JSON: its text is `$.body_text`, `$.body_invalid` says at which byte, and every assertion on `$.body` fails (HTTP-10). Before, each became `\uFFFD` and the answer could pass. Correct how the application encodes its text. The other drivers and the simulators no longer read such JSON either: a program's output, a message, an MCP server's answer, a column of type `json`, a line of a `custom` fake, a mail for the SES simulator and an OTLP/JSON request.

A gRPC call to a server that ended the connection before it sent its status is now ERROR `unreachable`, also when the server had sent its headers. It could be the fact `UNAVAILABLE`, so a step that expected that status passed on a server that had died. Such a step now needs a server that answers with the status itself; one that means to see the server gone checks that another way ([gRPC](../reference/drivers/apis.md#grpc)).

In the cli, compose, mcp, lambda and fs drivers, an answer, a copy or a program's start that ran out of time is now ERROR `timeout`, where some were `invalid_request`, `unreachable`, `query_error` or `unreadable_response`; and `timed_out` and `killed` are false for a program that ended by itself. A script that reads these causes from a report takes the new ones.

A browser or desktop step whose session ended is now ERROR `unreachable`: when Chrome or its page ended during the step, where it could be `timeout`, and when the desktop session ended and its output was closed before it was read, where it could be `unreadable_response`; the message of the second gives the session's exit code. A script that reads these causes takes `unreachable` too.

A local `run` prints a `Time:` line above its last lines, and `run --brief` does too when getting ready took longer than the scenarios and more than 10 seconds. A script that compares either output whole takes the new text; one that reads the `RESULT` line needs no change.

## 0.30 to 0.31

The [driver protocol](../reference/driver-protocol.md) is now version 3, and Proctor refuses a driver of version 2 (INT-24). In each repository driver, answer `hello` with `protocol` 3 and refuse another number; nothing else needs to change. A driver may now also answer `validate` with `changes`, when one act changes several things ([What `validate` answers](../reference/driver-protocol.md#what-validate-answers)).

A copy of an `http.burst` can now have a `method`, `path`, `identity` and `on` of its own, so different requests and different people race ([Requests at once](../reference/drivers/apis.md#requests-at-once)). Bursts you have keep their meaning, with two exceptions, both about copies that differ:

- Each copy's target needs its own guard (EXE-09) and state check (EXE-07). Before, one was enough for all, so a copy whose `query` or body named another target could go unguarded or unread. Add the missing read.
- In a `sequences` entry with a `model`, a write, delete or move can't be a burst whose copies have a `query`, `body` or `body_text` of their own (DSC-05), since the model can't say which of them counts. Leave it out of the model.

An `http.burst` now opens a connection for every copy before it sends the first, so over HTTP/1.1 the copies arrive closer together; one copy could take a connection an earlier request had left open, and arrived before the others. An application that takes fewer connections at a time than the burst has copies can now refuse one: raise that limit, or send fewer copies.

A fake's `where` with an exact `$.seq`, such as `where: { $.seq: 1 }`, now finds the entry; it never did, so a claim that no such entry exists passed for the wrong reason and now fails when there is one ([Reading what a fake received](../reference/drivers/fakes.md#reading-what-a-fake-received)).

With `app_logs: { otel: … }`, Proctor reads the receiver's log records once more after the last scenario, as it reads a log file, so a run can now fail, or end as an ERROR, under the report's `app_log_secrets` ([Application logs](specifications.md#application-logs)).

An authoritative run whose job is in a reusable workflow of another repository now compares the workflow that calls it with the base's: `trust.workflow_changed` is `true` when a pull request adds or changes the calling workflow, and the job summary says that the result isn't authoritative until the change is approved. It was always `not_applicable`, which now means that a workflow lives in another repository and nothing Proctor could compare differs. A verdict of your own that accepts only `not_applicable` now stops such a pull request. The checkout can stay as it is: the calling workflow's commit is the one the run tests. If that commit can't be read all the same, the run exits 4 (MODE-04). A run whose calling workflow lives in another repository but whose job's lives in yours no longer exits 4 for that: it reports `true` when the job's workflow is new or differs from the base's, and `not_applicable` when it doesn't. A local reusable workflow between the calling workflow and the job's still isn't compared; `proctor diff` lists it ([The authoritative report](../reference/reports.md#the-authoritative-report)).

`proctor diff` now lists a field of a simulator's answer that changed from `null` to `{}` or back ([Simulator route files](../reference/diff.md#simulator-route-files)).

`proctor diff` now lists a gRPC route added or moved ahead of another as `sim_route_match_widened`, no longer as added, when their messages hold one value in two spellings, such as `5` and `"5"` ([Simulator route files](../reference/diff.md#simulator-route-files)).

Saving a value with `secret: true` now fails its step when fewer than 4 characters are left without the line breaks at its ends, such as a three-digit code a command prints; before, the code alone still showed in the output. Give the test a longer value ([`secret: true`](../reference/specifications.md#saving-part-of-a-value)).

In a transcript or an approved log, a saved value of fewer than 4 characters that stands twice in a row, such as `ab` in `abab`, now stays as it is; the second one became `${name}`. Approve such a file again ([Approved transcripts](approvals.md#approved-transcripts)).

`proctor mutate` and `proctor discover` exit 2, no longer 3, when Proctor can't open the folders or locks of the instance they start, as `proctor run` does. Every command exits 2, no longer 3, when Proctor stopped a `git` that hung after Ctrl-C or SIGTERM while it looked for the repository.

A run whose `PROCTOR_ENV_FILE` can't be deleted after `down` now exits 2 and names the file, and a temporary folder that can't be removed is named on stderr ([What the scripts get](environments.md#what-the-scripts-get)).

A response, an excerpt or a log line that a report cuts at 4096 bytes now says how long the whole text was, such as `[cut at 4096 of 200016 bytes]`; it gave the length after a first cut. Both numbers count the text with its secrets hidden. An excerpt whose driver doesn't say that length ends in `[cut at 4096 bytes]` ([Reports](../reference/reports.md#steps)).

`proctor run --brief` now has a line for what stopped one instance while the others ran every scenario, such as a failed fixture, and for secrets in the application's log; it printed only a `RESULT` that wasn't PASSED ([Brief run output](../reference/cli.md#brief-run-output)).

A command whose output can't be written, such as to a full disk, now keeps its log, as every command that doesn't pass does.

`proctor approve` no longer reads an answer to a question it couldn't write, such as to a full disk or to a program that left; it exits 2 and approves nothing more ([Commands](../reference/cli.md)).

Closing the terminal, or leaving the program that reads the output, such as `head`, now interrupts a command as Ctrl-C does: it runs `down`, stops its drivers, removes its temporary files, keeps its log and exits 2. It ended Proctor alone, so `run`, `mutate`, `discover` and `env up` could leave an environment up, and `prove` left a `proctor-prove-` folder in the temporary folder, which you can delete. `proctor env up` whose output can't be written now stops its instance again. The messages of an interrupted command name all four signals: `interrupted (SIGINT, SIGTERM, SIGHUP or SIGPIPE)` ([How an interrupt ends a command](../reference/cli.md#how-an-interrupt-ends-a-command)).

With several instances, a log line that holds what another instance learned later is a secret now fails the run, as on one instance ([Application logs](specifications.md#application-logs)).

A secret of several lines, such as a private key, that the application writes to its log as it is, over several lines, now fails the scenario or the run, as a secret of one line does; a run that passed before can fail for it ([Application logs](specifications.md#application-logs)). A secret whose value ends in a line break, as one read from a file often does, now also counts when the application logs it without that line break, with the same effect.

A driver that stops while its steps are checked now gives one line, for the first step it left without an answer, with the number of its remaining steps; it gave a line for each. An expected text of your own that holds those lines needs the new one.

Two or more lines in a row of such a secret now show as `[redacted]` wherever Proctor writes, also in a step's output, an excerpt, a script's last lines and a driver's stderr. An approved transcript that holds them has to be approved again ([What Proctor enforces](../security-model.md#what-proctor-enforces)).

A mutant that only scenarios outside its `killed_by` failed is now `error`, no longer `killed_elsewhere`, when a `killed_by` scenario ended ERROR or didn't run, so `proctor mutate` exits 2 instead of 1 if no other mutant survived ([Mutation testing](mutation-testing.md)).

`ws.connect` now sets `body_truncated` when a refused handshake's body is longer than the 1,024 bytes in `body_text`; it was always false. A claim on such a `body_text` that the missing part could decide now fails ([ws](../reference/drivers/apis.md#ws)).

A `browser.click` whose link the server answers with 204, 205 or a download now has `navigated: false` and no `status`, also with `wait_for`: correct a claim that says otherwise ([Browser](../reference/drivers/browser.md)).

`proctor validate`, `approve` and `drivers pin` stopped with SIGTERM now stop their drivers and exit 2, as with Ctrl-C; SIGTERM ended Proctor alone, and a driver that was busy went on ([Commands](../reference/cli.md)).

Proctor starts an official driver up to 4 times to check the steps of a large suite: one copy for each 500 steps the driver has, at most one for each core, shared among the instances. The findings and their order stay the same. A repository driver is still started once.

`proctor run` without `--instances`, local, rehearsed or authoritative, now chooses how many instances it starts, up to `environment.instances.max`; it started one. The verdicts are the same, and a line on stderr names the number and what decided it. Without `instances.max` it still starts one, and says at the end of a longer run that passes how to allow more ([How many instances](parallel-instances.md#how-many-instances)). Give `--instances 1`:

- to replay with `--only` what one instance ran, in the same order
- to a run that uses something only one instance can have, such as a committed fake `file` that holds instance 1's ports; or set `instances.max` to 1
- to a run, or several, that must leave instance numbers free for others of the project at the same time, since a run that chooses can take every free number, and the next one then waits for it

`proctor run` without `--instances`, `proctor mutate` and `proctor discover` now wait, and say so on stderr, while other runs of the project hold too many instance numbers; they were refused (ENV-02). They still are when only kept-up instances are in the way, and so are `--instances` and `proctor env up` ([When no number is free](parallel-instances.md#when-no-number-is-free)).

An instance's drivers now start, and stop, several at once, at most one for each core. Drivers that fail to start are still all named, in the same order. In an authoritative run the instances' drivers get ready for their instances at the same time too. A repository driver must not rely on another driver having started before it.

`proctor prove` no longer turns a proof UNKNOWN because the machine is busy: it counts Z3's work for a whole proof, no longer 20 minutes, and processor time for one question and one run of the compiled function. A proof that ended UNKNOWN by one of those times can now be settled, or take longer to give up, and an `init` that waits forever ends after 1 minute, no longer 10 seconds ([Limits](../reference/proofs.md#limits)).

`proctor prove` settles several proofs at once, as many as the processors and the memory allow, with the same verdicts in the same order; your code still never runs for two proofs at once ([Several proofs at once](../reference/proofs.md#several-proofs-at-once)).

When Ctrl-C or SIGTERM comes, every command that reads a repository now waits for the `git` it is running, stops one that hangs after 10 seconds, and exits 2. In a command's very first lookup, and in all of `validate`, `diff`, `approve` and `drivers pin`, the signal ended Proctor alone, and a `git` that hung went on.

A text a driver marks as cut, such as `$.body_text` beside `body_truncated: true`, now ends before a value Proctor hides when the cut falls inside that value, so an approved transcript that holds such a text can change: read the received one and approve it again. Texts without the mark, and what is judged on them, stay as they were ([Cut text](../reference/specifications.md#cut-text)).

With `redact.json_paths`, the HTTP, WebSocket and MCP simulators keep `[redacted]` in place of a whole body or message that is meant as JSON but that they can't read as one JSON value, or whose object holds a key twice, and `body_invalid` then says in general words what is wrong. A claim on the `body_text` or `text` of such an entry has to change: claim `body_invalid`, the count or the status instead. In the MCP simulator, `client_info`, `protocol_version` and `capabilities` follow `json_paths` as well, and in the gRPC simulator `redact.fields` keeps `message_invalid` to general words ([Hiding what a fake records](../reference/drivers/fakes.md#hiding-what-a-fake-records)).

What the simulators keep of three more things follows their hiding rules, so a claim on one of them may have to change ([Hiding what a fake records](../reference/drivers/fakes.md#hiding-what-a-fake-records)):

- In the OpenID Connect simulator, a body that isn't written as `name=value` fields joined by `&` is kept as `[redacted]`.
- With `redact`, the message under `refused` holds `[redacted]` in place of a hidden value it quotes, and in the mail simulator an email's addresses, ID and date are hidden with their headers, as its subject was.
- In the MCP simulator, an entry names a `session` only when its request reached one.

`proctor skill install` writes the skill that teaches an agent to work with Proctor to `~/.agents/skills/`, or with `--project` to the repository's `.agents/skills/`, for coding agents other than Claude Code, whose plugin holds the same skill ([The skill](agents.md#the-skill)). Remove a copy you made by hand there first, or give `--replace`.

The folder `claude-plugin/` of Proctor's repository is now `agent-plugin/`. An installed Claude Code plugin updates as before; copy the Git pre-push hook from `agent-plugin/hooks/git-pre-push.sh` ([A Git pre-push hook](agents.md#a-git-pre-push-hook)).

`proctor prove` can now print `note:` lines under a PROVEN proof, for a rule that checks nothing or that the proof doesn't need, and gives them as `notes` with `--json`. Results and exit codes stay as they are ([Notes](../reference/proofs.md#notes)).

`proctor prove` now prints a line `trusts:` under a PROVEN proof that has a `requires` or whose code calls a function of Go's standard library, and gives it as `trusts` with `--json` ([What a proof trusts](../reference/proofs.md#what-a-proof-trusts)).

A proof can name wrong results under `refuses`, and is PROVEN only when its `ensures` reject them. `proctor diff` lists a removed or changed one as a weakening ([Wrong results](../reference/proofs.md#wrong-results)).

A proof can declare defects of the code under `mutants`, and `proctor prove --mutate` says which of them the proof notices, or, with `killed_by`, whether the rules you name do. Plain `proctor prove` plants none. `proctor diff` lists a removed or changed one as a weakening ([Mutants](../reference/proofs.md#mutants)).

A text in a rule may hold `//` and `/*`, such as `s != "//"`. Proctor took them for a comment and refused the rule.

`proctor prove --another-result ID` shows, for one PROVEN proof, a result the function doesn't give that its rules accept too ([Another result](../reference/proofs.md#another-result)).

A mutant's `killed_by` can name a step of a scenario and a check of that step, `{ scenario: USR-003, step: read, check: equal $.json.email }`, so that a failure for another reason no longer counts as a kill. A scenario's id alone means what it did ([Name what must catch a mutant](mutation-testing.md#name-what-must-catch-a-mutant)).

A mutant, also one of a proof, can say `harmless: true`: an edit users can't notice, which nothing may catch. What catches it is a `false_alarm` (exit 1). A suite without one gets the verdicts and exit codes it did ([Harmless edits](mutation-testing.md#harmless-edits)).

`proctor discover` now builds about half of a campaign's generated sequences from only some of the entry's operations, so each seed gives other sequences than before. A run can find what earlier ones missed, or miss with a small `budget.cases` what a seed used to find: raise `budget.cases`, or change the seed. Keep a counterexample you rely on as a scenario ([Replaying and promoting](discovery.md#replaying-and-promoting)). An entry whose possible sequences all run, once each, stays the same ([Operations left out](discovery.md#operations-left-out)).

A sequence entry can name under `must_see` the outcomes its sequences must reach; a run that never reached one is inconclusive (exit 2). `proctor diff` lists a removed or changed one as a weakening. A campaign without `must_see` gets the results it did ([Outcomes that must come up](discovery.md#outcomes-that-must-come-up)).

A sequence entry's `model` can list `states`, the moves between them and the answer to a move that must be refused, in place of `writes` and `deletes`. Proctor then tries the forbidden moves too. A run that didn't search every state and move is inconclusive (exit 2). A `model` with `writes` works as it did ([States and forbidden moves](discovery.md#states-and-forbidden-moves)).

A local `proctor run`, `mutate`, `discover` or `prove` that doesn't pass now keeps a log of its work in `~/.proctor/logs/` and names it in a last line on stderr. A script that compares stderr with a fixed text needs `--log off` ([The log of a run](../reference/cli.md#the-log-of-a-run)).

## 0.29 to 0.30

A claim or a `save` through a filter that compares a field a cut element lost, such as `json.id` of a ws message over 64 KiB, now fails, since the filter could pick that element too; it passed for the wrong reason. The same holds for a cut text the compared text could match, in any driver's result. Filter on a field that isn't cut, or narrow the read ([Cut text](../reference/specifications.md#cut-text)).

`none`, `count` and `any` on a list, in any driver's result, now fail when an element whose text was cut decides them, and so does `excludes` on a list or object that holds a cut part: claim on what isn't cut, or narrow the read ([Cut text](../reference/specifications.md#cut-text)).

A ws message that lost its `json` now has `json_truncated: true`, so a `keys` claim on such a message needs that name ([Sessions](../reference/drivers/fakes.md#sessions)).

## 0.28 to 0.29

Three checks that could pass on something nobody judged now fail. A step that starts to fail was passing for the wrong reason:

- Under `never`, `absent` through a filter that picks no element, and any claim through a filter that picks several, fails the step: claim `none` on the list, or filter on a value only one element has ([Paths](../reference/specifications.md#paths)).
- A fake's `where` with `contains` on a path that counts from the end of a list, such as `$.messages[-1].text`, sets `overflow` for an entry that lost its newest elements: count from the start, use `[*]`, or send less in one session ([Reading what a fake received](../reference/drivers/fakes.md#reading-what-a-fake-received)).
- A claim or a `save` that counts from the end of a list that was cut, or a claim through a filter on one, fails: count from the start, or narrow the read ([Cut text](../reference/specifications.md#cut-text)).

`proctor discover` runs every possible case once when all of them fit the budget, so such a table or entry has case ids `gen-all-<n>` or `seq-all-<n>`, an empty `seeds` list in the report and no `seed` on its counterexamples: a script that reads them needs `possible` and `all_tried` instead ([Every possible case](discovery.md#every-possible-case)).

In a container, a cli command now ends when its program does, as on this machine, not when the last child holding its output does: a claim on what such a child wrote later fails, so have the program wait for its children ([Commands in a container](../reference/drivers/programs.md#commands-in-a-container)).

`proctor run --only` runs the files in the order you name them, no longer in manifest order: name them in manifest order to keep it.

A scenario that sets a fault, answers, a script, a login or a seed on a fake without `for`, and takes longer than 10 minutes, is ERROR FAKE-07: give the step a `for` ([Faults and answers](../reference/drivers/fakes.md#faults-and-answers)).

The mail simulator now also records an IMAP command it refused: a claim that counts every received command, without a `where`, may need a new number ([Reads, seeds and faults](../reference/drivers/fakes.md#reads-seeds-and-faults)).

## 0.27 to 0.28

### Edits for 0.28

- `validate` refuses a value or key in a specification that JSON can't hold: an unquoted date, a number too long to hold exactly, and a key that isn't text (exit 3, INT-15). Each was compared or sent as something else, so a claim on it could pass for the wrong reason: quote it ([Values in YAML](../reference/specifications.md#values-in-yaml)).
- `validate` refuses a `proctor.yaml` key or list entry with no value, such as `invariants:` or `redaction:` above entries that are all commented out (exit 3, INT-15): give it a value, or remove it.
- `validate` refuses an empty claim, `{}`, in `any`, `none` or `count` (exit 3, EXE-03), and a `${...}` inside `[...]` or `\Q...\E`, or right after a backslash, in a `matches` pattern (exit 3, EXE-12): claim a value, and move the reference out. `any: { <list>: null }` now needs an element that is `null`, where any element met it, and a `contains` whose reference turns out empty is an ERROR ([Matchers](../reference/specifications.md#matchers)).
- `validate` refuses a second `dynamodb.put` of one key in a scenario when nothing between the two could delete the item, which always failed in the run (exit 3, DDB-06): use `dynamodb.update` or another key ([Puts of one key](../reference/drivers/aws.md#puts-of-one-key)).
- `validate` checks a file or folder joined to a runner's one-letter option, such as `make -fscripts/build.mk`, and the project file of a Maven command with `-fae`, `-ff` or `-fn` (exit 3, CLI-04): keep it in the protected tree ([cli](../reference/drivers/programs.md)).
- A key that takes true or false, such as an identity's `minted`, refuses `yes` and `"no"`, which it read as true and false (exit 3, INT-15): write `true` or `false`. `proctor-sim mail`'s `save_sent` does the same (exit 2).
- `validate` refuses two `fail`, `respond`, `script` or `login` steps of one scenario on the same target when the first must still be active, which always failed in the run (exit 3, FAKE-03), and a campaign's fault that overlaps one its scenario sets (exit 3, DSC-06): set both in one step, let the first be used up, or give the fault another target ([Faults and answers](../reference/drivers/fakes.md#faults-and-answers)).
- `validate` refuses `length` of a path that ends in a filter whose element isn't a list, which could never pass (exit 3, EXE-03): count the matches with `count`, or claim there are none with `none` ([Paths](../reference/specifications.md#paths)).
- An authoritative run or a rehearsal with a cli driver exits 4 (INT-23) when the checkout doesn't hold the tested commit, or holds other changes to it: check out the tested commit in the verify job, and write generated files elsewhere or list them in a committed `.gitignore`. It also counts a file a command names through a symbolic link as changed ([A cli suite](ci-github.md#a-cli-suite)).
- `report verdict` rejects a report that contradicts its own passes or leaves out what a run always writes, and refuses `--needs '{}'` (exit 3): give it a report as `run --report` wrote it, and the verdict job a `needs:` list ([The verdict](ci-github.md#the-verdict)).
- `proctor discover --replay` exits 2, not 0, for a counterexample nothing judged: run the campaign again when the specification it came from changed ([Replaying and promoting](discovery.md#replaying-and-promoting)).
- A verification role or user that passed can fail DB-04, and the run stops (exit 4): a PostgreSQL role that row-level security hides rows from, or that may run a `SECURITY DEFINER` function, `CREATE` in the database, or read a sequence or a large object, and a MySQL user that a grant to the anonymous user reaches. Each message names what to change ([PostgreSQL checks](../reference/drivers/databases.md#postgresql-checks), [MySQL checks](../reference/drivers/databases.md#mysql-checks)).
- A MongoDB connection to a server that isn't the writable primary, and a redis binding to a node of a Redis Cluster, are never ready (exit 2): name the primary, or a single Redis server.
- `mutants html` draws nothing when a mutated file changed at all since the run (exit 2), where it warned: run `mutate` again after a change ([The HTML report](mutation-testing.md#the-html-report)).
- `validate` refuses a policy entry no step uses in four more drivers (exit 3): a postgres or mysql connection (DB-07), a dynamodb table (DDB-01), and an sqs queue or a `peek_hold` queue no step peeks at (SQS-01, SQS-03). Remove it, or add the step it was written for.
- An authoritative run counts a changed file joined to a cli command's one-letter option, such as `-fscripts/build.awk`, so the change needs a code owner's approval (exit 4, INT-23) ([A cli suite](ci-github.md#a-cli-suite)).
- An authoritative run refuses a cli `container` that joins another container's namespace, has a device cgroup rule or request (`--gpus`), was started with `systempaths=unconfined`, or mounts a `.docker` folder (exit 4, MODE-06): start it without them. One with an ordinary volume, refused before, passes ([Commands in a container](../reference/drivers/programs.md#commands-in-a-container)).
- `proctor-sandbox` refuses an image that declares a `VOLUME`, such as a database's (exit 125): give the path a `--tmpfs PATH:SIZE`, or use another image.
- `proctor-sim http` and `grpc` exit 2 on an unquoted date, and `http`, `grpc`, `ws` and `mcp` on a number that can't be held exactly: quote it ([The file a simulator serves](../reference/drivers/fakes.md#the-file-a-simulator-serves)).
- A `matches` pattern with an unbalanced parenthesis, such as `x)|(?:order`, is refused in a simulator's file, a fake's `where` and a cli or http policy, where it matched part of a text: correct it.
- `validate` refuses an http header value that holds a control character (exit 3, EXE-01), where only the run did.
- Every driver refuses a `ca_bundle` that isn't a regular file, or isn't an absolute path, with one wording, and a certificate file over 1 MiB (exit 3): kafka, rabbitmq, redis, mongodb and cassandra waited forever for a named pipe, and `fake`, dynamodb and sqs took a relative path.

### What reads or counts differently in 0.28

- `never` fails a step whose claim found nothing on a list the driver left elements out of, or where a part that was cut could have matched: `any`, `present`, `contains` with `some`, and an index past the list's end. Each passed, though what it rules out may have been there: narrow the read so that nothing is left out ([Paths](../reference/specifications.md#paths)).
- A step whose `with` has two keys that are the same once their references are filled in is an ERROR, where one of the two values was sent at random.
- A driver that comes back after a crash with another `redact` list stops, where the values its first list hid could be printed.
- `report show`, `discover --replay` and `mutants html` refuse a named pipe, where they waited for it forever.
- `proctor diff` compares every specification the manifest lists, also one under `environments/` or without a `.yaml` name, compares a simulator's `.json` file, and lists a removed `proctor.yaml` as `not_analysed` and a check that became `never` as `time_check_changed`: expect weakenings it missed ([proctor diff](../reference/diff.md)).
- A last log line at a failing level counts before its line break is written, after one more `flush_wait` for its rest, and a run whose log can't be read after the last scenario exits 2, where it could exit 0 ([Application logs](specifications.md#application-logs)).
- A log export the receiver refuses while a scenario runs is an error of the log check, and a secret the log holds with escapes is found, where both passed ([Application logs](specifications.md#application-logs)).
- A secret in telemetry is also found in bytes, a scope's attributes or version, a `tracestate`, and an attribute another one with the same name hid; with `app_logs.otel`, also in a record's resource, scope and event name. Each passed.
- `$.attribute_keys` holds more names, such as `password` for a map attribute `password`, so an `equal` on the whole list may need them. An attribute sent twice is the list of its values, where the last one won.
- `otel.logs` with `severity_at_least` has `overflow: true` when it left out a record with a severity text such as `CRITICAL`, and `body_contains` or `attribute_contains` with an empty text is an ERROR, where the first counted 0 and the second matched every record.
- The receiver keeps a log record with an invalid trace or span id, with that id `""`, where it refused the whole export.
- A desktop session whose X server ended makes a step an ERROR (`unreachable`), where `desktop.window` found no window and `desktop.clipboard` an empty selection. `desktop.text` fails when two showing windows of an application share the title, where it could read the wrong one, and has `overflow: true` when a node's text can't be read, where the node had no text.
- The docker driver reads a bind of any path in `/var/lib/docker` or `/run/user`, and of `.docker/desktop`, as `docker_socket`, where it was `host_path`.
- A compose job whose service takes a secret or config from an `environment` variable gets the binding's value, where it never started, and the volumes an image declares go with the job's container.
- A line of the application's log with text after its JSON object, such as a second `}`, doesn't parse (ERROR `app_logs_unparsed`), and a WebSocket or MCP message with such text isn't JSON to the simulators: the first matches no `json` rule, the second gets 400.
- The mail simulator answers 501 to a `SIZE` that isn't a whole number, where it took the message.
- A DynamoDB write is sent once, and one whose answer is lost is an ERROR that says the table may hold it ([DynamoDB updates and deletes](../reference/drivers/aws.md#dynamodb-updates-and-deletes)).
- An environment invariant whose driver stopped is `invariant_error`, never `left_state_behind`.
- A command whose text output can't be written exits 2, where it exited 0, and a failed run with `--json` keeps its exit 1.
- `proctor env down` exits 2 when a kept instance's record can't be read, where it said nothing was kept up, and `run --rerun-failed` refuses a report without scenario results (exit 3).
- `report show --json` has `tables`, and `report show TABLE` prints the log lines that failed the table.
- After a failure skipped one of a scenario's acts, `eventually`, `consistently` and `never` take one sample, where they took their whole window ([Reading a failed run](failures.md#2-find-the-first-failing-step)).
- `browser.click` and `browser.hover` wait until their element stays in place, and are ERROR `timeout` on one that never stops moving, where they acted on the place it had been ([Browser checks](../reference/drivers/browser.md)).
- `discover` answers `unexercised` for a fault that never fired in a scenario that sets a fault or answers of its own, where it counted those as the fault ([Faults](discovery.md#faults)).
- A `--report` file exists before the run ends, marked `unfinished`, so a script that waits for the file must wait for the run instead ([Results and reasons](../reference/reports.md#results-and-reasons)).
- A run removes the folder of a checkout, its `shared/` included, that nothing used for 14 days, and one it can't remove is a line on stderr, where a deleted checkout's stopped the run ([Logs, numbers and what is left running](environments.md#logs-numbers-and-what-is-left-running)).
- With the `fake` driver, a `where` whose path is written with brackets, such as `$['route']`, and names a route the simulator doesn't have is ERROR FAKE-02, where it counted 0. `where: { $.command: STORE }` also reads `UID STORE`, as `FETCH` did `UID FETCH`, so a claim that the application changed no flags can fail now. Mail refused for its declared size leaves a `refusal` entry ([Fakes](../reference/drivers/fakes.md)).
- A driver stops what a call is doing when Proctor itself is killed, where a cli command or a query went on by itself.
- An excerpt of an http or grpc body shows a count of tokens, such as `max_tokens`, and a list of hits, such as `secret_hits`, as reports do, where some were `[redacted]`.

## 0.26 to 0.27

- `proctor diff` lists what a change adds without loosening anything the base checks, such as a `waive` in an added scenario, under `Additions`, with `additions` and `diff.additions` in `--json`, where it counted them in `weakenings`; its last `--brief` line counts them too. A script that reads those counts or that line takes the new ones ([Additions](../reference/diff.md#additions)).
- An `expect_logs` entry not seen in a scenario or table with a setup or verification step that didn't run is `NOT_RUN`, as is `app_logs.result` when nothing else is wrong, where both were `FAIL` ([Application logs](specifications.md#application-logs)).
- `discover --json` gives `also_failed` and `also_differed` as a list of objects, each a `case` and its `message`, where they were case ids, and `required` has `rows` and `passed`. A counterexample's `assertion.message`, and a difference's `application` and `reference`, are the shrunk row's, with the original's in `original_message` when it differs. `observed` lists the paths whose values varied first. A saved report from an older release doesn't replay: run the campaign again ([The discover report](../reference/reports.md#the-discover-report)).
- `discover` ends a shrink `unconfirmed`, where it was `flaky`, when a run that repeats the row gives no result. It shrinks each column to its simplest value before anything else, so a campaign can end on other shrunk rows. A log line that doesn't read leaves only its own row `unjudged`, where it was the whole batch, and takes a few more runs ([The application's log](discovery.md#the-applications-log)). A table with a counterexample runs its own rows once more ([Every failure](discovery.md#every-failure)).
- A step's assertions on `$.status` come first in the report, before those on other paths, and so on the line that gives a failure's cause.
- `validate` refuses a campaign with a `required` class `<column>.each` that has more values than the table gets cases (exit 3, DSC-03), which ran to the end and was inconclusive: raise `budget.cases` ([Choosing domains](discovery.md#choosing-domains)). It also refuses an approved transcript with a poll window in the form releases before 0.25 wrote, such as `1m0s` (exit 3, TRN-04), which failed only in a run: write `1m`, or approve the transcript again.
- A `desktop.keys` step is no longer tied to a later read just because both name the same window, so EXE-07 refuses one whose read would pass without the keys. Have the scenario type a text with `${run.id}` or a `${uuid.<label>}` and read that, or read the window before the keys too and expect something else ([Reads tied to the act](../reference/specifications.md#reads-tied-to-the-act)).
- `discover` and `mutate` give exit 3, not 2, when the binding `up` wrote doesn't read, as `run` does.
- An authoritative run that didn't pass prints a line before `PROCTOR RUN` that says whether scenarios failed, nothing ran or an approval is missing ([Reading a failed run](failures.md#1-read-the-first-line-and-the-exit-code)), `report verdict` puts the same after `REJECTED`, and the report has `approval_needed`. The summary line of a scenario that ended ERROR names the step and the start of its message. A script that compares these lines takes the new ones.
- `validate` prints an EXE-07 finding's rule once, as a note at the end, and each read that didn't count on a line of its own; `--json` and `--brief` give the whole message as before.
- `discover` prints how long each table's cases took under its counts, and a `WARNING` when nothing its `expect` saw varied. A case `budget.wall` cut off counts as `not_run`, where it was `unjudged` ([How a run goes](discovery.md#how-a-run-goes)).
- The Claude Code plugin's hook says once a session why its check couldn't run, and nothing when no protected file changed ([The Claude Code plugin](agents.md#the-claude-code-plugin)).

## 0.25 to 0.26

- `report verdict --mode local` refuses a report of a run with `--reuse-instance`: give it the report of a plain `proctor run`, which starts its own instance ([The verdict](ci-github.md#the-verdict)).
- `provenance.worktree_dirty` is `true`, so a local verdict refuses the report, for a difference that `git status` was told to hide, such as a sparse checkout, a file under `git update-index --skip-worktree`, or one listed only in `.git/info/exclude`, `core.excludesFile` or a `.gitignore` that isn't committed ([Provenance](../reference/reports.md#provenance)). Check the whole commit out, and list files to ignore in a committed `.gitignore`.
- `provenance.worktree_dirty` is also `true` when the working tree or HEAD changed between the start of the run and the end of its last scenario: have a committed `.gitignore` ignore what the environment's scripts, the application and the scenarios write into the checkout, or write it elsewhere, and leave the tree alone while a run is going.
- `report verdict --mode local` refuses a report whose `worktree_dirty` isn't `false` also when it names no commit, and one whose `instances.runs[]` lacks `kept: false` or an `up` that passed, which 0.26 writes: a job that keeps an older report runs again.
- `report verdict` rejects an authoritative report without `provenance.config` and `provenance.inputs`, which 0.26 writes: a job that keeps an older report runs again ([Inputs](../reference/reports.md#inputs)). `inputs` names the variables the run was given, never their values.
- `report verdict` prints more at the end of its `ACCEPTED` line, and `run --brief --reuse-instance` a `PROCTOR NOTE:` line: a script that compares either whole takes the new text.
- `validate` refuses a `lambda.invoke` step that claims only `$.status: 200` (exit 3, EXE-03), which passed when the function threw an error or ran past its timeout: claim its `$.result`, or add `absent: [$.error]` ([lambda](../reference/drivers/aws.md#lambda)).
- Every command that reads the repository refuses a Git older than 2.41 (exit 3), such as Debian 12's 2.39: install a newer one ([Git](install.md#git)).
- `discover` calls a catalogue entry `checked` only when every check in its `checked_by` passed. One with a check that was discarded or not run beside a pass is `partly_checked`, and the campaign inconclusive (exit 2), where it was `checked` and could exit 0: get each check it names to run ([Catalogue checks](discovery.md#catalogue-checks)). The summary's catalogue part counts them, and an `inconclusive` entry for drift names the checks.
- `discover` is inconclusive (exit 2) when a generated row, sequence or comparison with the reference, or a scenario or case an implication is on, gave neither a pass nor a failure, such as a call that ran past its time limit or a cleanup that didn't pass, where it was counted as `discarded` and could exit 0. `max_discard` limits only the rows the checks refuse. The report counts the others as `unjudged` and lists them in `unjudged_cases`, with their rows or steps, and the terminal and the progress lines give the count when there are any: a script that reads `discarded` for them reads `unjudged` ([Reading the result](discovery.md#reading-the-result)).
- With `app_logs`, `discover` runs the rows of a batch whose log failed again in halves, and a row that makes the application log an error is a counterexample (exit 1), as is a sequence, or a scenario with an `expect: pass` fault, that does, where all of them were counted as `discarded` and could exit 0. Fix what logs the error, or narrow the domain to values that shouldn't cause it ([The application's log](discovery.md#the-applications-log)). A campaign that finds such rows makes more runs, so it may need a longer `budget.wall`. A sequence's `catch` has the new `kind` `app_log`. A credential or secret in the log outside every scenario's window, which `run` fails, makes a campaign inconclusive (exit 2), where it said nothing: stop the application logging it.
- `discover` reports an `at_least` of 0 or less, or a pattern every whole number matches, as `not_mutated` where it was `killed` only because the value was close to it, and a `length`'s `at_least: 0` as `checks_nothing` (exit 1) whatever the length: raise that bound, or remove it ([Expectations](discovery.md#expectations)). The `RESULT` line ends with the number of expectations no change could test, when there are any.
- `discover`'s `expectations` changes text that every match of a `matches` pattern has to contain, in each alternative, not the pattern's last text. `^(created|refused)$` on `created`, `^ok( done)?$` on `ok` and `[0-9]+` on the text `123` are `killed`, where they were `checks_nothing` (exit 1). A pattern without such text is `checks_nothing` with `^` and `$` too, and when `(?s)` lets it match a last line break: `^.+$` and `^\S+$`, which were `killed`, now give exit 1, so expect what the value must be. One that refuses some text, such as `^.{1,10}$` or `^[^0-9]+$`, is `not_mutated` ([Expectations](discovery.md#expectations)).
- `discover` reads every failing assertion of a run, not only the first, so one campaign and seed can give other counterexamples, case ids and shrunk rows than in 0.25, and two claims of one `contains`, `any`, `none` or `count` list count as two assertions, told apart by the assertion's new `claim` ([Every failure](discovery.md#every-failure)). Shrinking keeps a try that fails the counterexample's assertion, first or not, unless it fails something the original didn't ([Shrinking](discovery.md#shrinking)). Its terminal output has new lines: `saw step …` under each table, and `also fails: …` and `cleanup step … didn't run` under a counterexample. A fault whose scenario must fail with it is a counterexample when the scenario also left state behind, though its cleanup ran.
- `validate` refuses a `discover` campaign whose `budget.shrink` is 1 to 6 (exit 3, DSC-02), which shrank nothing, since those runs only run the counterexample again: give 7 or more, such as 100, or 0 for no shrinking ([Shrinking](discovery.md#shrinking)).
- FIX-05 names every later step that expects a value an act sends, where it named the first one: more findings for one cause, in one round ([Values an earlier run left](../reference/specifications.md#values-an-earlier-run-left)).
- `proctor diff` lists a changed POST to a path that holds a `${...}` reference as a changed action, not as `observation_changed`, when the http policy's `reads` lists another path ([What a step reads](../reference/diff.md#what-a-step-reads)).
- `discover`'s `sequences` run steps that use an identity's value or a fixture's, such as `${bob.id}`, where the sequence was `not_run`; and its `expectations` keep a `${...}` reference in a changed `matches` pattern, and report `[\s\S]+` as `checks_nothing` (exit 1) also on a text that ends in a line break ([Expectations](discovery.md#expectations)).
- `discover` fails only the rows that leak a secret to a fake or into telemetry, not a row of each later batch that reads the old entry, and one leak is one counterexample that shrinks, replays and is promoted, where it was one for each place in the log ([How a run goes](discovery.md#how-a-run-goes)).
- `validate` and `discover` refuse a `control` class whose characters the step can't all take, such as NUL in a cli command's `stdin`, whatever the campaign's seed; some seeds were accepted, and `discover` then discarded each row that drew one. Drop the class, or give the characters the step takes as an `enum` domain ([DSC-10](../reference/rules.md#discovery-campaigns-dsc)).
- `browser.navigate` answers with the new page when the page being left, or a frame, changes its address in place as the step starts, where the step ended as ERROR `unreadable_response` ([Navigating a handle](../reference/drivers/browser.md#navigating-a-handle)).

## 0.24 to 0.25

The first list is what a suite, its scripts or its machine may need changed; the second is what reads or counts differently.

### Edits for 0.25

- Delete `$TMPDIR/proctor-instances/<project>/checkouts/` once, while no run of the project is going and no instance is kept up: folders there written before 0.25 hold no record of their checkout, so nothing removes them, and they can hold many gigabytes. The next run makes what it needs again.
- `environment` is required: `validate` refuses a `proctor.yaml` without it with one ENV-08 finding (exit 3), and so do `mutate`, `discover`, `approve` and `env`, where only a local `run` refused it and `validate` passed. `mutate` reports it as ENV-08, not MUT-01, and `run --reuse-instance`, `validate --reuse-instance` and `env` as ENV-08, not ENV-06. A suite that only validated, such as a fixture checked by another suite, gives `environment: { up, down }` with scripts, which `proctor init` writes ([Environments](environments.md)).
- `environment.instances.max` caps the instances of one project alive at once on the machine: those kept up with `proctor env up`, those runs hold, and the copies of `mutate` and `discover`. A run or `env up` that would need a number above it is refused (exit 3, ENV-02), naming what holds the others. A project whose suites run side by side, such as two checkouts or a run beside a kept-up instance, with `max: 1`, raises it. A `differential` discovery needs `max` of at least 2 (DSC-07).
- Without `-c`, a command reads the nearest `proctor/proctor.yaml` from the current folder, or the folder `-r` names, up to the repository's top level, not the top level's. Run from the top level, or give `-c`, where a subfolder has a `proctor/` folder of its own. Without `-c`, `diff`, `run --authoritative` and `ci approval` are refused (exit 3, MODE-01) when the nearest one differs in the base commit or the head, such as when the change removes a subfolder's suite: a CI job run from a subfolder gives `-c`.
- A flag given an empty value, a list with an empty item, such as `--only a,,b`, or a duration that isn't positive is refused (exit 3), and so is an empty argument; the duration is named as given, such as `--start-timeout must be a positive duration, got 0`. A script that passed `--only ""` to mean every scenario leaves the flag out.
- `--report` inside the protected paths, the configuration's folder, a `protected_paths` entry, `.github/`, a `CODEOWNERS` file or `.gitattributes`, `.gitmodules` or `.lfsconfig`, is refused before anything starts (exit 3), also when another refusal comes first, decided by the folders the path reaches, whatever its letter case; a part of the path that doesn't exist yet is compared without letter case, so `--report Codeowners` is refused too, and a protected path in a folder that doesn't exist yet is refused as protected, where it was told to create the folder. `protected_paths` is read from the working tree's configuration before any other refusal, and an authoritative run checks the path again against the tested commit's. When Proctor can't read the protected paths, such as for a bad `-c` or a configuration that doesn't load, it writes no report inside the repository and says so on stderr (`proctor <command>: no report written to FILE: it is inside the repository, and Proctor couldn't read the protected paths (…); give a path outside the repository`); a path outside it is written, so a refusal for a bad `-c` or `-r` is in the report, where it was dropped. A refusal before the command starts writes `--report` with or without `--json`, where it needed `--json`, and one that can't says `no report written: <why>`. An authoritative run with a bad `-c` reports MODE-01 alone, without the INT-08 it added. A `--report` that ends in a separator, `.` or `..`, such as `out/r.json/` or `out/r.json/.`, is refused as naming a folder (`--report out/r.json/. ends in ".", so it names a folder; …`), where `out/r.json` was written. A part of the path that exists is compared by the file system. When neither the name nor the protected entry it meets exists, a name with characters beyond ASCII may be the entry, since a file system may fold or normalize it: two such names count as the same, and such a name counts as an ASCII entry only when it becomes that entry, ignoring letter case, once `ſ`, `ı`, `İ`, the Kelvin sign (U+212A), `ß`, `ẞ`, the ligatures U+FB00 to U+FB06, U+037E and U+1FEF are replaced by their ASCII forms and the characters Unicode calls default-ignorable, such as U+200C, U+00AD and U+FE0F, which HFS+ and some Linux file systems ignore, are left out: `ß.json` is refused when `ss.json` is protected and missing, and `报告.json` is written. A name not listed as given that reaches a file the folder lists under several names, hard links to one file, is refused (`… lists under 2 names, A, CODEOWNERS, hard links to one file, so Proctor can't tell which of them it is; …`), where it could overwrite the protected one. Inside a repository Git can't open, such as one whose `.git/config` doesn't parse, the report is withheld with Git's error (`… couldn't read the protected paths (Git can't open the repository that holds it: <error>) …`), where it was written, and `-r` there reads `-r X: <error>`, where it read `-r X isn't a folder in a Git repository`; a command given such a `-r` ends its refusal `; Proctor can't read that repository until git status works in that folder`, where it said to give `-r` a folder inside a Git repository. Output folders are judged the same way ([Output folders](../reference/cli.md#output-folders)): `run --received` and `--browser-screenshots`, `discover --promote`, `mutants html --out`, and the received and instance folders under `TMPDIR`, are refused (exit 3) inside, or holding, another repository's protected paths, such as that repository's top level, and inside a repository whose protected paths Proctor can't read, where only a folder inside `-r`'s repository was refused; every `--browser-screenshots` refusal ends `(MODE-08)`. A report or output folder is also refused inside a repository nested in another's protected folder, judged by every repository that holds it, and inside a Git directory (`.git` in any letter case or other form by the same rule, a bare repository or a separate Git directory, also one that sets `core.worktree`; a worktree kept in a bare repository's folder is judged as the repository it is): `… is inside D, a Git directory, where Git keeps the repository's own files; Proctor writes nothing there: give a path outside it`, where it was written. A folder Git can't judge, such as a bare repository whose `config` doesn't parse, is refused too (`… Git couldn't tell whether that is a Git directory …`). A `--report` that names a protected folder itself, such as `--report .github` where there is none, is refused as inside the protected paths, and one that names a missing folder that holds a `protected_paths` entry is refused too (`… would be a file in the place of a folder that holds protected paths of …`), where a file was written in the folder's place; `--report docs` is still written. Every command with `-r` refuses, before it starts (exit 3), a `TMPDIR` that doesn't exist, isn't a folder or can't be read (`TMPDIR X doesn't exist; set TMPDIR to a folder that exists`), and one inside protected paths, those of the configuration `-c` names or the nearest one included, inside a Git directory or in a repository whose protected paths it can't read, where only `run`'s instance and received folders were checked; a refusal that `TMPDIR` causes ends `set TMPDIR to a folder outside them` (or `outside that repository`), where it said to give a folder, and the output-folder refusal reads `so no run changes the files another run checks`, where it read `so a run never changes the files a run checks`. A `-c` that reaches a file its folder lists under several names, hard links to one file, is `MODE-01: -c X names a file that DIR lists under 2 names (A, B: hard links to one file), so Proctor can't tell which proctor.yaml it is; give -c as the folder lists it`. A `--report` in another Git repository than `-r`'s, or given when `-r` isn't one, is also judged against that repository's protected paths: those of the nearest `proctor/proctor.yaml` above its folder, and `.github/`, `CODEOWNERS` and the others in any case. Whether the report's folder can be written is asked of the system, so Proctor creates no file there, and `--report` is refused on a system other than Unix.
- Durations everywhere, in specifications, driver policies (cli `timeout` and `grace`, database `timeout`, compose, lambda and cassandra settings), step `with` values (a fake's `for`, `delay` and `lifetimes`, browser `advance`, cli rpc `delay`), simulator settings files and duration flags, take `ms`, `s`, `m` and `h` only: `before_expiry` and `flush_wait` no longer take Go's other units, `1500us`, `1ns`, `.5s`, `+1s` and a bare `0` are refused, and `budget.wall` is at most `24h`. A plain positive number without a unit gets `"5" has no unit; give a duration with a unit (ms, s, m or h), such as 5ms or 5s`, and any other refused text `isn't a duration with a unit (ms, s, m or h), such as 500ms, 10s or 1h30m`; a driver's refused policy duration reads `<key>: <that message>`, such as `timeout: "soon" isn't a duration …`, in the cli, compose, sqlite, mysql, mongodb, postgres, cassandra, lambda, browser and fake drivers.
- Validation refuses a `${` without its closing brace in a step's `with` (EXE-02).
- `report verdict --mode local` refuses a report whose working tree had uncommitted changes when it names a commit, and no verdict prints "the run's result is …" when a failed scenario, a violation or the selection already explains it, so a verdict's list of unmet conditions is shorter; `--received` refuses a folder that isn't empty in every run; a binding URL whose port is outside 1 to 65535 is refused when the driver starts (exit 3); `approve` without `--received` takes only this checkout's runs.

### Changed behavior and output in 0.25

- `proctor diff --base X` alone compares with `HEAD`. Its refusals read `proctor diff: <RULE>: <message>` on every path.
- Rule IDs and exit codes:
  - A commit the repository lacks is INT-08 in `diff`, an authoritative run and `ci approval`, where some of them gave INT-09; `validate --commit` refuses it as a bad flag value with no rule ID (exit 3), as before, now in the words `proctor validate: --commit: commit "X" isn't in this repository; check the name, or fetch the commit`.
  - A `-c` that isn't a clean path from the top level, or has no folder in its path, is MODE-01 (exit 3) in every command, where `diff` gave INT-08 or INT-01 (exit 4). A command that reads the working tree (`validate` without `--commit`, a local `run`, `mutate`, `discover`, `approve`, `drivers pin` and `env`) also refuses, before anything starts, a `-c` that names no file or names a folder, and, without `-c`, a repository with no `proctor/proctor.yaml` in the folder or a folder above it, as MODE-01 (exit 3), where it gave INT-01 (exit 4); a command that reads a commit still reports a configuration the commit lacks as INT-01 (exit 4).
  - `ci approval` without `GITHUB_TOKEN` or `GITHUB_REPOSITORY`, or with a `GITHUB_REPOSITORY` that isn't `owner/name`, is MODE-07 (exit 3), where it was INT-23 (exit 2).
  - An `official` name that isn't an official driver, and a repository driver without `image` under `--drivers-in-images`, are INT-12 (exit 3) from `validate`, where they failed when the driver started (exit 2).
  - `discover --authoritative` is refused under OD-15 (exit 3), as `mutate --authoritative` is.
  - `proctor sims download DIR` refuses a `DIR` that is a file or a symbolic link with exit 3, saying which, where it exited 2.
  - `proctor help` given a name that is no command, such as `proctor help foo`, exits 3, where it exited 0; `proctor completion` alone prints its help on stderr and exits 3, as the other commands that only group commands do, where it exited 0, and `proctor help` lists it ([`proctor completion`](../reference/cli.md)).
  - `env status` exits 2, with why on stderr, when it can't tell whether a run holds an instance's number, where it said nothing.
  - `proctor-sim` refuses a bad, unknown or valueless flag in one line naming the flag and what it takes, an empty item in `ses --identity`, such as an unset variable, an argument after `help` or `version`, and an argument to `otel` or `ses`, each with exit 2, where it accepted them or ignored the argument; `proctor-sim MODE -h` prints the mode's flags on standard output.
  - `diff -r` beside `--base-dir` or `--head-dir` is refused.
- Paths are read as the system reads them: `--report`, `--received`, `--browser-screenshots`, `discover --promote`, `mutants html --out` and `-r` follow each symbolic link before a `..`, from the physical current folder, so `link/../r.json` names the folder above the link's target, where it meant `./r.json`, and the file written is the one checked; a `.` or `..` after a part that is a file is refused (`out/f isn't a folder`), and a `.` after a part that doesn't exist as missing, where both were dropped from the text of the path; MODE-06 compares the same physical paths with the cli wrapper's mounts. A `-r` outside Git is read the same way, so `validate -r link/..` checks the folder above the link's target, where it checked the current folder. A `-c` whose folder is a file is `MODE-01: -c X names no file; …` (exit 3), and one that can't be read `MODE-01: -c X can't be read: <why>`. A `-c` in other letter case than the file system's, such as `PROCTOR/proctor.yaml` for `proctor/proctor.yaml` on a case-insensitive disk, is refused (`MODE-01: -c PROCTOR/proctor.yaml is proctor/proctor.yaml on disk; give -c proctor/proctor.yaml, …`), and `-r` in other letter case names the configuration as spelled on disk.
- `--help` prints no `(default [])` after a list flag. `mutants html` reads `Wrote N files (1 file page) to <--out as given>`, and discover counts one in the singular: `budget: 1 case a seed, …, shrink 1 run`, `table T: 1 case, …`, `… 1 more discard in the JSON report`. Duration flags take Proctor's grammar alone and give its own message: `--ready-timeout 5000000us` or `1µs` is refused with `--ready-timeout: "5000000us" isn't a duration with a unit (ms, s, m or h), such as 500ms, 10s or 1h30m`, `1.5` with `--ready-timeout: "1.5" has no unit; give a duration with a unit (ms, s, m or h), such as 1.5ms or 1.5s`, and `0.0` as `0` is, as not positive.
- `--json`: every refusal prints one document with `result`, `exit_code` and `errors`, the rule's ID first in each error where one applies; `diff --json`'s `result` is `compared`, never `passed`, and its `unparsed` list is gone, since a file that doesn't parse is a `not_analysed` weakening; an empty list is `[]`, not `null`, and a field a report doesn't have is left out, such as a file weakening's `scenario` and a local report's `drivers`, `tables`, `identity_check` and `received`; `version --features --json` is refused. A script that read the old forms reads the new ones ([Reports and exit codes](../reference/reports.md)).
- An interrupt during `prepare`, `up`, the readiness wait or `down` marks the scenarios not run NOT_RUN `aborted`, not `instance_not_started` or `environment_not_ready`, and the report `aborted: true`; `env up` reports one as `aborted: true` too.
- Durations are shown in the same grammar, never Go's (feature `durations.shown`): `1h`, `10m`, `1m30s`, `1.5s`, `250ms`, not `1h0m0s` or `10m0s`, in messages and the terminal, the drivers' and simulators' messages, `--help`'s defaults (`(default 45m)`), `proctor diff`'s weakenings (`time_limits.max_window 1m became 5m`), a fixture run's `before_expiry` in the report and a transcript's poll window, so an approved transcript that holds a window such as `window: "1m0s"` fails `transcript_changed` until you change it to `1m` or approve it again with `proctor approve` after a 0.25 run; a duration from a file is shown exactly as it reads, such as `1m1.118s` where it read `1m1.1179999999999999s`, one under a millisecond in milliseconds with a fraction, such as `0.4ms` where it read `0ms`, elapsed times are rounded to the millisecond, and an environment script's line reads `up ok 349ms` where it read `up ok 0s`. `proctor diff` reads durations in the same grammar, so a step `timeout` changed to Go-only text such as `5000000us` is the weakening `step_timeout_longer` (`… but one side doesn't parse; read the file diff`), where it was an ordinary change.
- Terminal output a script may match:
  - An official driver's line always names its kind, `<name> official <kind> <version>`, the name padded to the longest (feature `drivers.kind_always` replaces `drivers.kind_once`); the run summary's sampling line counts each pass once and the separate TIME-05 `Note:` line is gone.
  - `env up`, `env down` and `env status` start each instance line with `Instance: instance N (<name>);`, and `env up` labels the instance's folder `Folder:`. The instance's folder, its binding and the scripts' logs are named under `TMPDIR` as it was given, such as `/tmp/…`, not through every symbolic link resolved, such as `/private/tmp/…`, in the terminal and in the reports' `log` fields, the run and env reports' `instances.runs[].dir` and `logs`, `env status`'s `checkout`, the run report's `received`, `approve`'s `Received:` line and the missing-binding message, as `-r` folders and `proctor sims download`'s folder are.
  - Every command's `--help` is wrapped at 96 characters, its flags and command list included, and 18 commands' one-line summaries are shorter.
  - `proctor init` prints at most one line about `requires`, without release arithmetic.
  - `mutate --mutants` and `run --only` given an id that differs from a known one only in letter case suggest that one.
  - A step whose `retry.while` the act still matched reads `after 3 tries in 1.2s`; a missed `eventually` reads `within 2s (5 samples)`.
- Messages a script may match:
  - Counts read in real singular and plural forms, never `(s)` and never a plural for one: `proctor diff`'s `(1 assertion lost)` and its `--brief` count line (`1 weakening, 0 changed actions or expectations, 0 added steps, 1 protected file changed`), discover's summary and its `--json` `summary` and `inconclusive` (`0 counterexamples`, `ran 1 of 1 scenario with a fault`, `from seed 1`), mutate's baseline message, INT-09's `has 1 parent`, a list's `expected 1 element, got 2`, discovery's `1 case` and `after 1 run`, a fixture's `(1 step, …)`, a partial run's `1 of 1 scenario selected`, the app-log check's counts, `expect_one_of lists 0 expectations`, a transcript change's `29 lines removed and 25 added`, `4 lines added` or `1 line removed`, in the report's `transcript.lines_changed`, in `diff` and in `approve`, and words fitted to one or none: a filter `doesn't pick the 1 element of $.x` and `picks no element, since $.x is empty` where it said `picks none of the 1 element` or `none of the 0 elements`, `the one element the filter picks doesn't contain the expected text`, the app-log check's `the 1 line written during the scenario doesn't read as json … skipped it; it is under first_unparsed`, and an implication's `its if didn't match the 1 fact`.
  - Type errors name the key path and the value as given: `<path>: expected a mapping, got a number 3` where it read ``cannot unmarshal !!int `3` into map[string]interface {}``, also in a table's case, and a simulator's settings file gives `line N: expected a mapping, got a number 3` where it ended `got a number 3 {}`; `expected a whole number, got true` where it read `got true or false true`, `expected text, got true; quote it` where it read `got true (true or false); quote it`, and a table dimension's `has true, unquoted` or `has the number 2`.
  - Messages say `folder`, `file` and `symbolic link` where they said `directory`, `regular file`, `symlink`, `tree` or `blob`, such as INT-13's `should be a folder holding protected inputs`, and start with the command's name.
  - MODE-01 for a `-c` without a folder reads `--config "proctor.yaml" has no folder in its path, but proctor.yaml must sit inside a protected folder of its own`, and the working-tree refusals of `-c` start with the rule, such as `MODE-01: -c proctor names a folder, not a file`.
  - ENV-02 reads `--instances 3 is too many: <config> allows 2 instances of this project up at once on this machine (environment.instances.max, 1 when it isn't set); give at most 2, or, once each instance's up script gives it its own state, such as its own host ports, container names and database, raise instances.max`, for local and authoritative `run --instances` (where `<config>` is `the base commit's proctor.yaml`) as for `env up`, and DSC-07 the same way: `… but <config> allows 1 instance of this project up at once on this machine (…); once …, raise instances.max to at least 2`; ENV-08 points at `docs/guides/environments.md`, not at `proctor init`.
  - INT-15 quotes a value of the wrong kind whole and names the key it belongs to, or only the line where that is ambiguous; a one-step table's shared `with` or `expect` mistake, and TBL-05, are reported once, at the table's place, starting `table T case X …` or `tables[N] case X …`, without the scenario id.
  - `proctor-sim`'s settings-file errors quote what they got as `got text that starts with "…"`, and a short text whole.
  - A driver that didn't answer names the request in words, such as `the driver didn't answer its "close" request` and `unreadable result of the "hello" request`.
  - EXE-07 and EXE-09 show an act's targets as written, such as `${run.id}`, not `{}`; a mutants file's decoding errors name `mutants[N]`.
- `proctor diff`'s `detects_proctor` leaves out Markdown files at the repository's top level and under `docs/`, and an `assertion_removed` on `$.stdout_text`, `$.stderr_text` or `$.body_text` names what the step now asserts on the same output read as JSON.
- `proctor diff` counts other weakenings, so a workflow that counts or gates on them sees other numbers. In a verification step, a removed `equal` on `$.stdout_text`, `$.stderr_text` or `$.body_text` whose step now has an `equal` that takes no value saved from an earlier answer on the whole of the same output read as JSON, `$.stdout_json`, `$.stdout_jsonl` (and the same for stderr) or `$.body`, is listed with the other changes as replaced, not as `assertion_removed` (feature `diff.same_output_equal`); and a removed `excludes`, `keys`, `length`, `unordered`, `any`, `none` or `count`, or a `contains` whose text holds a reference, that an `equal` on a value holding its path now checks is listed with the other changes as covered by that `equal`, where it was `assertion_removed`, or `assertion_weakened` when the `equal` is on its own path. In a `never` step it stays one `assertion_weakened`, which now names the matcher that became the `equal` where it named the added `equal` ([`proctor diff`](../reference/diff.md)).
- Exit codes and reports when `--report` can't be written at the end: an authoritative run, as a local one, keeps the exit code of a run that didn't pass, such as 4 for an integrity violation, and turns only a pass into 2, where an authoritative run always exited 2; with `--json`, both print the report on stdout with why in `errors`, where an authoritative run printed nothing. The terminal keeps the command's own `RESULT` line, with its selection and system notes, and changes only its word and exit code when the exit code changes, such as `RESULT: ERROR (exit 2, local, non-authoritative; 1 of 3 scenarios selected)`.
- Report fields: a failed `any` that claims values of the elements gives the closest element as `actual`, not the whole list (feature `report.any_closest_actual`); a `count`, `any` or `none` on an empty list says `the list is empty`, and a failed `any` on a list of one element says `the 1 element doesn't have these values` (or `isn't this value`), where both said `none of the N elements`.
- `validate`'s terminal output: a driver explanation several steps share is printed once, with the steps listed, and the checks a file that can't be read holds back are named once, in one `Note:` after the findings; a finding names the path of keys and indexes, such as `scenarios[0].steps[0].expect`.
- `discover`: a campaign stopped before any part ran, by `prepare`, `up`, the reference's `up`, the drivers' first start or its readiness, or an interrupt during them, reports `no part ran: <why>` with the stop as the only entry of `inconclusive`; the terminal prints the stop once, as `Stopped:`, not again as `INCONCLUSIVE`, and labels the scripts' lines `Up:` and `Down:` (the reference's `up:` and `down:`), where both read `Script:`. A fault whose control run didn't run is reported as not tried, and the faults' count line reads `faults: N planned: …`.
- Labels a script may match: an instance's problem is labelled `INVALID` or `INTEGRITY` when that is its exit code, not `ERROR`; an authoritative run's own failures, such as a report that couldn't be written, are labelled `ERROR` whatever its exit code; a rehearsal's header reads `Repository:      skipped (rehearsal)` where it read `-`, and `Workflow change:` where it read `Workflow changed:`.
- Runs, `env up`, `env down` and `env status` take and probe instance numbers under one lock per project, `slots.lock` in `$TMPDIR/proctor-instances/<name>/`, so a probe never makes a run see a number as held.
- A run that takes instance numbers removes the state under `$TMPDIR/proctor-instances/<project>/checkouts/` of a checkout that no longer exists, unless an instance kept up names it ([Environments](environments.md)).

## 0.23 to 0.24

- An authoritative run whose tested commit adds a lint, type-check or static-analysis suppression outside the protected paths stops (exit 4, INT-26) until a code owner approves the head and the run gets `--approved-head`. A workflow without an approval job adds one ([Approval from GitHub](ci-github.md#approval-from-github)).
- `report verdict` needs `trust.suppressions_added`: write the report and run the verdict with the same release.
- Discovery reports drop `generator.version`, and generated cases differ from 0.23's for the same seed: run the campaign again and save its new seeds and counterexamples.
- A table cell ending in `$` no longer joins the next cell into a reference: write a reference in one cell.

## 0.22 to 0.23

- A key that takes text refuses a number, `true`, `null`, a date or empty text (INT-15): quote such a value (`id: "7"`), and remove a key rather than giving it `""`. A whole-number field refuses a fraction or `null`.
- `project` is required and must hold an ASCII letter or digit (ENV-01). Instance names, and the Compose projects and folders a script builds from them, start with it.
- `proctor diff` reports more weakenings: `suppression_added`, `git_settings_changed`, an expected `$.status` moved from 400–599 to 200–299, and a `never` step's narrowed assertions.
- A mutant edit without `replace` deletes `find`, and one whose `replace` is empty text is refused (MUT-01): leave `replace` out to delete.

## 0.21 to 0.22

- A claim through a filter on a list a driver cut (`overflow: true`) fails, except `any`, `present` and `contains` with `some`. Narrow the read so the list isn't cut, or claim with `any` or `contains` `some`.

## 0.20 to 0.21

- A cli `observe` step whose claims a run that prints nothing already meets is refused (EXE-03): claim what the command's own output shows ([CLI checks](../reference/drivers/programs.md#cli-checks)).
- `cli.run` and `cli.output` report `cpu_user_ms`, `cpu_system_ms` and `max_rss_kib` on the host: scrub them in `transcripts.scrub` and approve transcripts that hold a cli step's result again.
- Terminal mode sends keys in the encoding the program asked for, such as the kitty keyboard protocol.
- The run summary says a pass "relied on sampling".

## 0.19 to 0.20

- A JSON report keeps the first 64 KiB of an assertion's `expected` or `actual` longer than that, with its full length in `expected_cut` or `actual_cut`.
- Values print `<`, `>` and `&` as they are, not as `\u003c`, `\u003e` and `\u0026`.

## 0.18 to 0.19

- Below an entry a fake cut, `equal`, `differs` and `excludes` on a list marked `<list>_truncated: true`, and claims through `[*]`, a filter or a negative index there, fail. A negative index on a list a driver left elements out of (`overflow: true`) fails too: claim by an index from the start.
- `desktop.text` counts a node it couldn't read as making the tree incomplete (`overflow: true`), and looks further for `focused`.

## 0.17 to 0.18

- A fake read no longer sets `overflow` for a cut entry; claims that a cut part could change fail. Fields renamed: the mail simulator's `body_truncated` is `text_truncated` and `html_truncated`, an attachment's and a ws message's `truncated` is `text_truncated`, and `sqs.peek`'s and `desktop.text`'s `truncated` is `overflow`, with `overflow_reason`.
- A fake `where` path with a negative index is refused (FAKE-01).

## 0.16 to 0.17

- A retried cleanup that still matches `retry.while` when `within` runs out fails (EXE-15 refuses a retry whose every accepted answer matches `while`).
- EXE-03 judges a claim on a path `equal` fixes against that value, EXE-13 reads paths in one spelling in `expect_one_of`, `retry.while`, invariants and fixtures, TIME-14 no longer counts a lower bound on a `_ms` fact as waiting, and an invariant can't use `retry` or `expect_one_of` (INV-01).
- `ci approval` gives MODE-01 (exit 3) for a `-c` at the root or not in clean form.

## 0.15 to 0.16

- `proctor-sandbox` and the cli `container` proof refuse a mount that holds Docker's socket or a place Docker's clients find one, such as `/var/run`, `/run/user` or Docker Desktop's `~/.docker/run`: mount only the folders the commands need.

## 0.14 to 0.15

- Instance names and folders hold the instance's number in two digits: `PROCTOR_INSTANCE_NAME` and `${instance.name}` are `<project>-01`, and the folders `$TMPDIR/proctor-instances/<project>/01/`. A script that builds the name, such as `<project>-$PROCTOR_INSTANCE`, writes `<project>-$(printf %02d "$PROCTOR_INSTANCE")`, and a fallback for running it outside Proctor, such as `${PROCTOR_INSTANCE_NAME:-shop-1}`, names `shop-01`. `PROCTOR_INSTANCE` and `${instance.index}` stay plain numbers.
- Only scenarios in placed files and fixtures change their `${run.id}`: a placed scenario's is `<run>i<NN>-<scenario>` on any number of instances, one included, and a fixture's `<run>i<NN>-fixtures`. An expectation of the old form, such as `i1-F-001`, writes `i01-F-001`, and a transcript whose response counts the run id needs approving again.
- Take down every environment kept up with `env up` with 0.14 first: 0.15 looks only in two-digit folders. Instance folders with one-digit names, such as `$TMPDIR/proctor-instances/<project>/1/`, are left from releases before 0.15; delete them while no Proctor run or kept-up environment of that project is going.
- A scenario or table case with the id `fixtures` is refused (INT-02), and `proctor diff` reports `step_reordered`, a longer `timeout`, `wait` or `repeat` on the step an assertion moved to, and `not_analysed` for a repeated id.

## 0.13 to 0.14

- `desktop.keys` refuses a key that isn't an X keysym name, such as `return` for `Return`, and a modifier the keymap has only on a shifted level, such as `meta` in Xvfb's.

## 0.12 to 0.13

- `run --authoritative` no longer takes `--binding`, `--env-file` or `--base-environment`: every authoritative run starts the base commit's environment, whose `up` writes the binding. Move the step that wrote the binding into `up`, pass the workflow's values with `--environment-var`, and drop the flags.
- `--timings` and `timings.json` are gone; instances take files from one queue, so which instance runs a file can change between runs. An instance that stops fails the run while the others go on.
- The report's `provenance.sha256.binding` moved to `instances.runs[].binding_sha256`.

## 0.11 to 0.12

- `diff`, `ci approval` and an authoritative run's protected-change count check `requires` on the head's `proctor.yaml` (INT-22).
- `mutate` exits 1, not 2, when a mutant survived before the run stopped: read the report's `stopped` field.

## 0.10 to 0.11

- EXE-07 ties a read through `contains` or `matches` only by a whole value the act sent, such as `contains: "note-${run.id}"`.

## 0.9 to 0.10

- In CODEOWNERS, a rule ending in `*` covers only the files directly in that folder, as on GitHub, and a `protected_paths` folder needs a trailing `/` (INT-13).
- `ci approval --label` counts a label only when it was added after the head's first run, and a team-owned file counts as approved only when the base branch's rulesets require code-owner review.
- An authoritative run refuses a cli `wrapper` mount that overlaps Proctor's `TMPDIR`, `--received`, `--report`, `HOME` or its cache (MODE-06): give Proctor a `TMPDIR` of its own outside every mount. `${instance.dir}` is out of reach of sandboxed commands there.
- `report verdict` refuses a malformed report.

## 0.8 to 0.9

- `requires.features` is gone: `requires.proctor` alone names the series, or the lowest release of it.
- `environment.name`, `environment.binding`, `parallel_safe`, `report.excerpt_bytes`, `time_limits.min_interval`, `time_limits.max_samples` and tables' `setup_from` are gone: move `environment.name` into `project`, have `up` write `$PROCTOR_INSTANCE_DIR/binding.yaml`, and give every table an `id`.
- Removed flags and commands: `--call-timeout`, `--timings REPORT`, `report verdict --run-id` and `--run-attempt` (use `--github`), `diff --fail-on-weakening`, `mutate --scenario-progress`, `proctor -v`, `logs normalize` and `mutants generate`.
- `proctor version --features` prints `name release` per line.

## 0.7 to 0.8

0.8 is the first series `requires.proctor` names: replace `">=0.7.0"` with `"0.8"`, delete every `version:` key from `proctor.yaml`, the manifest and specifications, move each repository driver to driver protocol version 2 ([Protocol upgrades](repository-drivers.md#protocol-upgrades)), and follow the [0.8.0 release notes](https://github.com/bezmoradi/proctor/releases/tag/v0.8.0), which list every edit, such as `waive: { EXE-07: <reason> }` for `no_state_check` and `official: fake` for the stub drivers.
