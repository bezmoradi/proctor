# Rules

Every message from `validate`, `run`, `integrity`, `diff` and the drivers names the rule it applies, such as `EXE-14` or `INT-22`. This page lists each rule with what it refuses or reports and how it ends the command. A rule doesn't have an exit code of its own when it fails a step: then the step is FAIL or ERROR, and the run's exit code follows from the results (see [Exit codes](reports.md#exit-codes)).

In the Exit column, 3 means invalid input and 4 an integrity violation; `validate` reports both before anything runs, and `run` refuses to start. "Step" means the rule fails or errors one step at run time. "Reported" means Proctor records it and the result doesn't change.

## Integrity (INT)

| Rule | What it refuses or reports | Exit |
|---|---|---|
| INT-01 | A manifest or specification path that is absolute, holds `..`, a backslash or NUL, or isn't in clean form, and a specification the manifest lists that isn't there | 4 |
| INT-02 | A repeated or invalid specification id or a path listed twice in the manifest, and a repeated or invalid scenario, table, case or step id; while a scenario or case id repeats within one file, the checks built on the drivers' descriptions of its steps, such as EXE-07, EXE-09 and FIX-05, are skipped for it | 3 |
| INT-03 | A scenario or table case left without a result, reported NOT_RUN `not_started` | 4 |
| INT-04 | A manifest that lists no specifications, or a specification with no scenarios | 4 |
| INT-05 | A `.yaml` or `.yml` file under `proctor/` that the manifest doesn't list, outside the files and folders that are exempt (see [Configuration](configuration.md)): `validate`, a local `run`, with `--binding` or with the environment scripts, and `mutate` find it in the working tree before anything starts, and `integrity` and an authoritative `run` in the commit | 4 |
| INT-07 | A protected file that can't be read | 4 |
| INT-08 | A Git error, or a folder entry that isn't a file, folder or link, while `proctor diff` reads the commits or folders it compares | 4 |
| INT-09 | A base and tested commit without exactly one merge base, or a test merge whose parents aren't the base and the pull request head | 4 |
| INT-11 | More than one CODEOWNERS file; in authoritative mode, a CODEOWNERS error GitHub reports at the base, no `GITHUB_REPOSITORY` and `GITHUB_TOKEN` to ask with, or a 404 from GitHub, whose message says whether the base has no CODEOWNERS file or GitHub can't see the repository or commit; a rehearsal doesn't ask GitHub | 4 |
| INT-12 | A driver with both or neither of `official` and `program`, a step or invariant whose `do` names a driver or whose `identity` names an identity `proctor.yaml` doesn't configure, and a `program` that isn't a clean path inside the repository | 3 |
| INT-13 | A symbolic link, or anything but a folder, where protected inputs live (4); a `body_file` that is absolute, holds `..` or `${...}`, ends in `.yaml` or `.yml`, or passes through a symbolic link (3) | 4 or 3 |
| INT-14 | A protected file with a Git attribute that can hide its diff, such as `diff`, `binary`, `filter` or `export-ignore` | 4 |
| INT-15 | A specification that doesn't parse as strict YAML into the specification format, a specification or manifest whose `version` isn't 2, and a table case whose `with` or `expect` doesn't parse; while a listed specification doesn't parse or can't be read, its finding comes first and the checks that need the whole set are skipped: policy entries, relations and coverage sets nothing uses, FIX-08, and approved files no scenario owns | 3 |
| INT-16 | Reported: each file only `protected_paths` protects has a `protected_paths:<path>` key in the authoritative report's `provenance.sha256` | Reported |
| INT-17 | A driver program whose checksum differs from its pin or from the official checksums built into `proctor`, in authoritative mode a repository driver without a pin for the job's platform, and for `proctor drivers pin --check` a pin that differs from a build of the driver's source | 4 |
| INT-18 | A `policy_from` that names the driver itself or a driver `proctor.yaml` doesn't have | 3 |
| INT-19 | A file under `proctor/approved/` that no opted-in scenario owns, or an approved folder that can't be listed | 3 |
| INT-20 | A `relations` entry that names a target no step reports, or a `shows` entry no act and later read use | 3 |
| INT-21 | A repository driver's program outside a protected folder, behind a symbolic link, not a regular file, over 256 MiB, or tracked by Git (4); a driver whose `hello` doesn't list exactly `operations`, or a repository driver that answers `no_state_change` or `outside_application`, `shows` for a step that acts, or a target, `shows`, `destructive`, `fixed_target`, `state_check` or `no_state_change` for a step that computes (3) | 4 or 3 |
| INT-22 | A `requires.proctor` version this build is below, a `requires.features` entry it doesn't list, or a used feature `requires.features` leaves out | 3 |
| INT-23 | In authoritative mode, with a cli driver: a tested commit that makes a protected change, or changes a repository file a cli command's `program` or fixed `args` name, without `--approved-head` naming the tested head, so no cli command starts; a run without both the base and the tested commit, or with a cli driver whose policy can't be read, since its commands can't be compared with the base; and an `--approved-head` naming another commit (4), or empty (3) ([A cli suite](../guides/ci-github.md#a-cli-suite)) | 4 or 3 |
| INT-24 | A driver that speaks another protocol version than this `proctor`, or doesn't say which, refused when it starts, before any step, in `validate`, `run` and `mutate`; the message names the driver, both versions and how to rebuild it ([Protocol versions](../guides/repository-drivers.md#protocol-versions)) | 3, or 2 for an official driver |

See [Installation](../guides/install.md#requirements) for `requires`, [Features](features.md) for the uses INT-22 finds, and [Repository drivers](../guides/repository-drivers.md) for INT-12, INT-17, INT-21 and INT-24.

## Mode, change kind and reporting (MODE, CHG, REP, OD)

| Rule | What it refuses or reports | Exit |
|---|---|---|
| MODE-01 | A `proctor.yaml` at the repository root rather than inside a protected folder, a configuration path that isn't clean, and in authoritative mode a binding, an `--env-file` or a cli or desktop `wrapper` inside the checkout | 3 |
| MODE-03 | Authoritative mode without the job's OIDC token, with one that doesn't verify, or with one naming another commit, repository, run or attempt; a rehearsal (`--rehearse`) skips it, with MODE-04 | 4 |
| MODE-04 | Authoritative mode can't compare the workflow that ran with the base branch's | 4 |
| MODE-05 | `--authoritative` without `--report`; with `--json`, the refusal's report is printed on stdout | 3 |
| MODE-06 | An authoritative run, or its rehearsal, whose binding gives a cli driver no `wrapper`, so its commands would run on the job's host ([A cli suite](../guides/ci-github.md#a-cli-suite)) | 3 |
| CHG-01 | An unknown `--change-kind` or `--change-kind-source` | 3 |
| CHG-02 | Protected changes that don't fit the claimed change kind | 4 |
| CHG-03 | The reference workflow's `kind` job: two `proctor:` labels, or one naming no kind, fail it before anything is built | workflow |
| REP-06 | A bad `redaction.json_paths` or `redaction.headers` entry (3); the identity check's answer for another user, with both IDs hidden | 3 |
| REP-10, OD-15 | Reported: earlier attempts of the same workflow run that failed a scenario for the same commit and inputs, in `earlier_attempts` | Reported |
| REP-11 | An authoritative binding that names nothing the run tests, whose `image` or an `images` entry lacks equal `built_digest` and `running_digest`, or whose `programs` entry lacks an absolute `path` to a regular file whose SHA-256 is its `built_sha256` | 4 |
| REP-13 | The reference workflow's `verdict` job: fails unless the report is a passing authoritative report for this commit, run and attempt | workflow |
| OD-16 | Reported: a protected file whose CODEOWNERS rule names none of `protected_owners`, as `UNOWNED`; without `protected_owners`, one `UNOWNED` line counts the protected files | Reported |

See [Authoritative mode](../guides/ci-github.md) and [`examples/github/`](../../examples/github/README.md).

## Identities (AUTH)

| Rule | What it refuses or reports | Exit |
|---|---|---|
| AUTH-01 | An identity type other than `none` or `bearer` | 3 |
| AUTH-02 | A specification, or the http binding's `headers` or `secret_headers`, that sets `Authorization`, `Proxy-Authorization` or `Cookie` itself, since credentials come from identities and cookies from a cookie jar | 3 |
| AUTH-03 | Two identities or variants that send the same credential or share an `id` or `user_id` value, an identity value a step uses that the binding lacks, and an identity variable that is unset, empty or holds a line break | 3 |
| AUTH-04 | The identity check: a bearer identity whose `GET <path>` answers another user ID, or that has no `values.user_id` (3; 2 when the request errors) | 3 |
| AUTH-06 | A step that sends a `variants` credential without expecting 401 or 403 | 3 |
| AUTH-07 | `${secret.<name>}` where no secret may stand: outside the arguments the operation takes a secret in, a signature's key, `excludes` and `differs` ([Where a secret may stand](specifications.md#where-a-secret-may-stand)); or a secret `proctor.yaml` doesn't declare | 3 |
| AUTH-08 | A minted identity used before a step of its scenario or table row saves its credential, or in an invariant or a table's `setup` or `teardown`; a `credential_for` without `secret: true`, on an identity that isn't declared `minted`, repeated in a scenario, or in a table's `setup` or `teardown`; `${<identity>.<key>}` for a minted identity; `minted` on a type other than `bearer`; and a binding that lists a minted identity (see [Credentials a step obtains](specifications.md#credentials-a-step-obtains)). A minted identity a fixture step saves the credential of may be used by any scenario, table setup and teardown, and invariant; a scenario that also saves its credential, and a fixture step that uses a minted identity before an earlier fixture step saves it, are refused ([Fixtures](../guides/specifications.md#fixtures)) | 3 |

See [Configuration](configuration.md) for identities, variants and `identity_check`.

## Steps and execution (EXE, FIX, HND)

| Rule | What it refuses or reports | Exit |
|---|---|---|
| EXE-01 | A `do` that isn't `<driver>.<operation>` of a declared driver, a variant without an identity, and a header the HTTP client sets itself (`Content-Length`, `Transfer-Encoding`, `Connection`) | 3 |
| EXE-02 | A malformed `expect`, a `save` name that isn't a letter or `_` followed by letters, digits or `_`, a `save` `capture` that isn't a valid pattern with exactly one group, and a `${...}` reference a step, expectation, `expect_logs` message or invariant can't use, such as `${instance.folder}`, a saved value no earlier step saves, a malformed [time](specifications.md#times) or [signature](specifications.md#signatures), or a signature outside `with` | 3 |
| EXE-03 | A step that acts or observes without an expectation (a [compute](../concepts.md#acts-observations-and-state-checks) step needs none), a 2xx http step that asserts only its status, a cli observe that asserts only its exit code, a `contains` with an empty text, an empty list or a repeated text, an `at_least` or `at_most` that isn't a number or one `${name}` reference, a `length` that isn't a whole number or bounds, has no bound, an unknown key, `at_least` above `at_most` or only `at_least: 0`, a path Proctor can't read, such as one with `[*]` or a filter with `&&`, an `absent` of a path that ends in a filter, and matchers that contradict or repeat each other on one path, such as `absent` with `equal`, `present` with `equal`, `at_least` above `at_most`, or a `none` that forbids what an `any` requires | 3 |
| EXE-07 | A step that changes state without a later state check that reads what it changed; a `no_state_check` without a reason, outside verification, on a step that observes or computes or that its driver says changes no state, or on an act a later step already checks; a `waive` naming a rule that can't be waived | 3 |
| EXE-09 | A destructive request on a fixed target with no earlier guarding read and no waiver; at run time, such a cleanup act is sent after a failure only when one of the steps that guard it passed and none failed (`cleanup_unguarded`) | 3 |
| EXE-10 | The app-log check: a line at a failing level that the scenario's `expect_logs` doesn't list fails it (step); a binding and `proctor.yaml` that disagree about `app_logs`, or an `expect_logs` message that uses a value saved with `secret: true` (3) | Step or 3 |
| EXE-11 | A path the operation's fact can't hold, a filter that could never pick an element, a claimed value of a kind no element can be, or a matcher on the wrong kind of value (3); at run time, a `none` claim or a zero `count` whose keys no element has, or whose value no element is of the kind of (step) | 3 or step |
| EXE-12 | A `matches` pattern that is invalid, over 1 KiB or matches empty text, and an `excludes` with an empty text, an empty list or a repeated text | 3 |
| EXE-13 | A matcher that names one path twice in two spellings | 3 |
| EXE-14 | An empty `cleanup` or `teardown`; in cleanup or teardown, a step that computes, a step that observes without `eventually`, uses `consistently` or `never`, saves, opens a handle with `as` or has `no_state_check`; and an `unless_passed` that is empty, outside cleanup, names no setup or verification step (in teardown, no setup step), or sits on a guarded destructive act on a fixed target | 3 |
| EXE-15 | `retry` outside cleanup or on a step that observes, together with `eventually`, without `while` or without an expectation for the answer after it, and a `within` or `every` that TIME-07 would refuse | 3 |
| EXE-16 | `expect_one_of` outside cleanup, together with `expect`, with fewer than two expectations, or with one that states nothing | 3 |
| EXE-17 | `repeat` in cleanup or teardown, together with `eventually`, `consistently`, `never` or `as`, or on a step that computes; a `repeat.times` below 2 or above `time_limits.max_samples`, a `repeat.check` other than `each` and `last`, and `${repeat.index}` outside the `with` and `expect` of a step with `repeat` ([Pacing and repeating a step](../guides/specifications.md#pacing-and-repeating-a-step)) | 3 |
| FIX-03 | A read-only check, such as `docker`, `redis`, `otel` or `stub.received`, in setup, which goes through the application | 3 |
| FIX-05 | A value a scenario writes and a later step that acts or observes matches that doesn't hold `${run.id}` or a saved value, when the matching step's inputs don't hold either, unless the writing step waives it with a reason ([Values an earlier run left](specifications.md#values-an-earlier-run-left)) | 3 |
| FIX-08 | A setup operation that no verification step exercises with that outcome, unless it is a non-destructive act whose state a later verification step of its scenario checks, or it computes; for a [fixture](../guides/specifications.md#fixtures) step, unless it computes | 3 |
| FIX-09 | Fixtures: an empty `fixtures.steps`; a fixture step that opens or uses a handle, or uses a value a scenario saves, `${row...}` or a value only a later fixture step saves; and a `${fixture.<name>}` that names no value a fixture step saves ([Fixtures](../guides/specifications.md#fixtures)) | 3 |
| FIX-10 | `fixtures.refresh` without a fixture step that saves a credential (`credential_for`), or with a `before_expiry` that isn't a duration from `1s` to `24h` ([Refreshing a credential before it expires](../guides/specifications.md#refreshing-a-credential-before-it-expires)) | 3 |
| HND-01 to HND-09 | Handles: an invalid name in `as` or `on`, a repeated `as`, an `on` naming no earlier handle or another driver's, a step with both `as` and `on`, a handle on an operation that doesn't open or use one (or a missing one where it does, unless the operation makes it optional, as `http.request` does for a cookie jar), a handle in a table's setup or teardown, or anywhere in a table whose rows are one step, and `as` with `eventually`, `consistently` or `never` | 3 |

See [Specification format](specifications.md#validation) and [Writing specifications](../guides/specifications.md).

## Tables, timing, transcripts and logs (TBL, TIME, TRN, ALG, MUT, INV)

| Rule | What it refuses or reports | Exit |
|---|---|---|
| TBL-01 | A table without `columns`, a column name that isn't lower-case letters, digits and `_`, or a column no step uses; a table with `steps` that also has `do`, `with`, `expect` or another key of its steps, or whose `steps` is empty | 3 |
| TBL-03 | A row that isn't a list with one cell per column | 3 |
| TBL-04 | A table with both `setup` and `setup_from`, a `setup_from` that names no earlier table, or a `teardown` on a table with `setup_from` | 3 |
| TBL-05 | `${row...}` in `do`, a key, a step's field other than `identity`, `variant`, `with` and `expect` (in cleanup, also `expect_one_of` and `retry`'s `while`), teardown, a table's `expect_logs` or outside a table, or naming no column or the case id; a value a row's step saves used in teardown | 3 |
| TBL-07 | Coverage: a missing or repeated combination, or in a sampled `mode` a missing pair or value, a bad `covers` or `mode`, an unused set or dimension, and a bad exception | 3 |
| TBL-08 | A table's `eventually`, `consistently` or `never` samples each row on its own | — |
| TBL-09 | A table's cleanup step that acts destructively on the same target after every row when a setup step acts on that target or the target is built from a value setup saves, so the first row's cleanup would undo the setup | 3 |
| TIME-05 | Reported: a passing `consistently` or `never` step has a `notice`, since samples can't see a change between them | Reported |
| TIME-07 | A sampling window or interval that is missing, invalid or past `time_limits`, and a bad `time_limits` value | 3 |
| TIME-08 | Reported: due samples a slow sample overran, counted in `samples_skipped` | Reported |
| TIME-11 | `eventually`, `consistently` or `never` on a step that acts or computes, and `save` with `consistently` or `never` | 3 |
| TIME-13 | A step `timeout` over `time_limits.max_call` or its driver's limit for the call (a cli command's `timeout`, a postgres connection's `timeout`, a lambda function's `timeout` and 2 s), zero, negative or without a unit, a driver's limit over `max_call` for a step without its own `timeout`, and a `run` or `mutate` `--call-timeout` over `max_call`, before anything starts | 3 |
| TIME-14 | `eventually` with only absence claims on a read that reports what has arrived so far, which would pass before anything arrived | 3 |
| TIME-15 | A step's `wait` that is invalid, without a unit or longer than `time_limits.max_window`, a `repeat.every` that is invalid or shorter than `time_limits.min_interval`, and repetitions that span more than `max_window` ([Pacing and repeating a step](../guides/specifications.md#pacing-and-repeating-a-step)) | 3 |
| TRN-01 | A `transcript` value that isn't `true` or `false` | 3 |
| TRN-03 | A bad `transcripts` setting or scrub rule | 3 |
| TRN-04 | An approved transcript's path outside `proctor/approved/`, or two that differ only in letter case | 3 |
| TRN-05 | A `transcripts.max_bytes` outside 1 byte to 8 MiB | 3 |
| ALG-01 | An `approved_log` value that isn't `true` or `false`, and `approved_log: true` without `app_logs.approved` in `proctor.yaml` | 3 |
| ALG-02 | `app_logs.approved.fields` missing or too long | 3 |
| ALG-03 | An approved log's path outside `proctor/approved/`, or one shared by two scenarios or tables | 3 |
| MUT-01 | A `mutation` key that is missing or bad, such as a `binding` that isn't an absolute path outside the repository, a script that isn't there, or `up` and `down` left out without `environment`, a mutants file that can't be read or isn't a list of valid mutants (such as an id that isn't in the form a scenario's id takes, `baseline`, or two ids that differ only in letter case), and a mutant whose edits don't apply to the files as they are (a `find` found another number of times than `count`, not at its `line`, or edits that overlap). A finding several mutants share is one line, with their count and ids | 3 |
| INV-01 | An invariant that acts or computes, or that uses `save`, `as`, `on`, `variant`, `consistently`, `never`, `no_state_check`, `waive`, `unless_passed`, `wait`, `repeat`, `${run.id}`, a saved value or `${row.…}` in `with` or `expect`; an empty `invariants`, and an invariant with an invalid or repeated id, without `do` or without an expectation | 3 |

See [Writing specifications](../guides/specifications.md), [Approved transcripts and logs](../guides/approvals.md) and [Mutation testing](../guides/mutation-testing.md).

## Environments and instances (ENV)

| Rule | What it refuses or reports | Exit |
|---|---|---|
| ENV-01 | An `environment` without `up` or `down`, a script path that isn't clean and relative to `proctor/` or isn't there, a `binding` that isn't an absolute clean path holding `${instance.dir}`, `${instance.index}` or `${instance.name}`, a `name` that isn't 1 to 40 lower-case letters, digits and single dashes, an `instances.max` outside 1 to 32, and a reference in a driver policy other than `${instance.index}` and `${instance.name}`, besides `${instance.dir}` in a cli command's `dir` (at its start), `args` and `fixed_env`, or a `${` there without its `}` | 3 |
| ENV-02 | `--instances` without `environment`, below 1, above `instances.max`, above 1 without `parallel_safe: true`, with `--binding` or with `--authoritative` | 3 |
| ENV-03 | With `parallel_safe: true`, a docker driver's `scope` value without `${instance.name}` or `${instance.index}`; in any configuration, a docker step's or invariant's `labels` filter on a label every scope entry filters, whose value matches no scope value on instance 1 or 2, so it can never match | 3 |
| ENV-04 | A manifest `group` that isn't lower-case letters, digits, `_` and `-` or whose files aren't listed one after another, a `place` other than `every_instance_first` or `every_instance_last`, a placed file in a group, a placed file not at the manifest's start or end, and a `split` other than `scenarios` or on a placed or grouped file | 3 |
| ENV-05 | A run on instances that didn't run every selected scenario once, and each placed one once per instance; a missing scenario is NOT_RUN `not_started` | 4 |

See [Parallel instances](../guides/parallel-instances.md).

## Drivers

Each driver checks its own steps, policy and binding during `validate` and before `run` sends anything (exit 3), and reports problems it finds while running as an ERROR step (exit 2). See [Drivers](drivers.md).

| Rule | What it refuses or reports | Exit |
|---|---|---|
| HTTP-02 | `${secret...}` or `${fill(N)}` outside an http body or headers or a `browser.fill` value | 3 |
| HTTP-04 | A binding without `user_agent`, or a specification or the binding's `headers` that sets `User-Agent` | 3 |
| HTTP-05 | A path that doesn't start with `/` or holds `?`, `#`, `\`, a space or a control character once values are inserted, a specification or the binding's `headers` that sets `Host`, a `host` that isn't a lower-case host name or matches none of the binding's `virtual_hosts`, and a request that would leave the target | 3 or step |
| HTTP-08 | A path in an http step's `expect` or `save` that names a response header with capital letters, since the fact holds header names in lower case, or a header both expected and absent | 3 |
| HTTP-09 | A list `length` on a request without query parameters, which may count records other runs created, unless waived with a reason | 3 |
| HTTP-10 | An assertion on `$.body` when the body claims to be JSON but isn't valid JSON | Step |
| HTTP-11 | A bad `reads` entry, and a step whose body matches more than one `reads` entry, or has a field name holding `${...}` on a path whose entries match by `body` | 3 |
| HTTP-12 | A `reads`, `shows` or `destructive` entry no step uses | 3 |
| HTTP-13 | A claim on a text a driver cut, beside `<x>_truncated: true` | Step |
| HTTP-14 | More than one body, a bad `body_base64`, `body_fill` or `body_file`, and a body over `max_body_bytes` (an ERROR step when its size is known only once values are inserted) | 3 or step |
| HTTP-15 | How `http.open` and `http.frames` read NDJSON and SSE streams | — |
| WS-01 to WS-03 | A bad `ws` path, a `ws.send` without exactly one of `json` and `text`, and a bad `auth` or one without an identity | 3 |
| BROWSER-01 to BROWSER-06 | A bad `path` or query name, a bad `auth` or one without an identity, bad selectors, a bad `wait_for` or a click with `wait_for` that doesn't expect `$.wait_for_met: true`, a bad `fill` value, and a bad or repeated `origins` entry | 3 |
| BROWSER-07, BROWSER-08 | A bad `browser.authenticator` `credential` (a `user_handle` that is empty or over 64 bytes, a bad `rp_id`, or `resident_key: false`), and a `browser.clock` without exactly one of `advance` and `set`, or with one it can't read | 3 |
| CLI-01 to CLI-06 | A bad or unused command, a program that isn't there or isn't executable, a `dir` that isn't a clean folder, a variable a command gives twice across `env`, `fixed_env` and `step_env`, and a `step_env` that lists `PATH`, `HOME`, `TMPDIR` or an `LD_` or `DYLD_` variable; an `env` variable without a binding value, or a binding `wrapper` that isn't an absolute path to an executable file or changed during the run; an undeclared command, too many arguments, a step's `env` variable its command's `step_env` doesn't list, and a NUL or a control character other than tab, line feed and carriage return in a step's argument or `env` value; an `observe` program, a repository file an argument or a step's `env` value names, or a `wrapper`, that a pull request can change; a step that doesn't expect `$.exit_code`; and a `network: none` command where the driver can't cut the network, as its probe shows before the first scenario. `validate` checks the programs it can read from the repository, and `validate --binding` and `run` the rest ([CLI checks](drivers.md#cli-checks)) | 3 |
| CLI-07 | Processes a step starts: `start: true` on an `observe` command, with a `grace` over 5s, or where the driver can't stop a process group (a system other than Unix), and a `start: true` no `cli.start` uses; a `cli.start` on a command without `start: true`, and a `cli.stdin` without `text` or `close: true`, or whose `text` holds a NUL or more than 1 MiB (3); at run time, a `cli.start` while 16 processes are open, and a `cli.stdin` after stdin was closed or while an earlier write waits (step, ERROR `invalid_request`); a handle close after which something outside the process group still holds the output open is reported with the handle, and a passing scenario becomes ERROR `handle_close_failed` ([Processes](drivers.md#processes)) | 3 or step |
| FS-01 to FS-03 | A bad or unused root in the fs driver's policy; a binding root that is missing, isn't a clean absolute path, isn't in the policy, or lies inside the repository or holds it; and a root the policy doesn't name, a bad `path` or `exclude`, or a claim on another format's field | 3 |
| FS-04 | A path through a symbolic link, a file with more than one hard link, and a root or a folder on its way that is no longer the folder the driver started with | Step |
| DB-01, DB-03, DB-07, DB-08 | A missing or bad `query` or `args`, a bad schema or object name, a connection that declares no objects, and a connection `timeout` that isn't a duration above 0 and at most 1m | 3 |
| DB-04 | The check that the verification role can only read the declared objects and owns none; when it fails, nothing runs | 4 |
| DDB-01 to DDB-03 | A table that isn't a policy alias, a bad `key` or `item`, and an `index` on `get` or naming no index | 3 |
| DDB-04, DDB-05 | A `dynamodb.update` without `set` or `remove`, or whose `set` or `remove` names an attribute of `key`, an attribute twice, or one in both, and an empty `condition`; and a bad set: `$ss`, `$ns` or `$bs` beside another key, a set that isn't a list or is empty, an element of the wrong type, or an element given twice ([DynamoDB updates and deletes](drivers.md#dynamodb-updates-and-deletes), [DynamoDB sets](drivers.md#dynamodb-sets)) | 3 or step |
| DESKTOP-01 | A bad desktop step: a `window` written through `${...}`; a `keys` entry without exactly one of `press`, `down`, `up` and `wait_ms`, a key that isn't a keysym name or a `+` combination of them written as a value, a `down` without a later `up` or an `up` without an earlier `down`, waits over 60 s in all, and an `audio` `start_ms` at or past the chain's waits; a sound that isn't a `.wav` file; a `text` holding a NUL; and a `selection` through `${...}` (3); at run time, a sound without a RIFF WAVE header and a step whose deadline comes before its chain's waits (step) | 3 or step |
| DESKTOP-02 | A `window` that isn't an alias of the policy's `windows`, and an alias no step uses | 3 |
| DESKTOP-03 | A bad policy: an alias that doesn't match `^[a-z][a-z0-9_-]{0,31}$`, a window without `title`, `title_prefix` or `class`, both `title` and `title_prefix`, a control character, and more than 32 windows | 3 |
| DESKTOP-04 | A bad binding: no `wrapper`, one that isn't a clean absolute path to an executable regular file or has more than 64 arguments, one in the repository's unprotected tree, a bad `audio_sink`, and a key ending in `_env` (3); a wrapper whose SHA-256 changed since the driver started (step) | 3 or step |
| DESKTOP-05 | The session through the wrapper: one that ends before the helper answers, such as `docker exec` to a container that isn't running, keeps the driver not ready, and a helper that doesn't answer by a step's deadline ends the session, ERROR `timeout` ([Desktop checks](drivers.md#the-binding-and-the-session)) | Step |
| DKR-01 to DKR-03 | A bad `scope` policy, a bad socket binding, and bad arguments | 3 |
| DKR-05 to DKR-07 | A request off the driver's fixed list of paths, an answer outside the filter, and a mount the driver can't judge | Step |
| LAMBDA-01 | A `function` written through `${...}`, and a bad `lambda.url`: a `path` that doesn't start with `/` or holds `?`, `#`, `\`, a space, a control character or a `.` or `..` segment, a header name that isn't lower case, `authorization` beside an identity, a method through `${...}`, both `body` and `body_text`, and a body on a `GET` or `HEAD` (a path is checked again once values are inserted, an ERROR step) ([lambda](drivers.md#lambda)) | 3 or step |
| LAMBDA-02 | A `lambda.url` on a function without `url: true` in the policy | 3 |
| LAMBDA-03 | A function that isn't an alias in the policy, and an alias no step uses | 3 |
| LAMBDA-04 | A bad policy: no functions, an alias that isn't lower case, a `shows` entry that names the function itself, an unknown one or one twice, or stands without `url: true`, and a `timeout` that isn't a whole number of seconds from 1s to 15m | 3 |
| LAMBDA-05 | An endpoint that isn't `http://<host>[:<port>]` with a loopback address, `localhost`, a name under `.localhost` or `.internal`, or a single-label name, an AWS address, and a binding key ending in `_env` (3); a name that resolves to an address that is neither loopback nor private, which fails `proof local_endpoints` and stops the run (4), and a connection to such an address, which the driver doesn't make (step) ([Lambda endpoints](drivers.md#lambda-endpoints)) | 3, 4 or step |
| LAMBDA-06 | A step whose function's emulator still runs an earlier invocation, its own or an earlier step's, when its deadline comes, ERROR `timeout` ([Function errors and timeouts](drivers.md#function-errors-and-timeouts)) | Step |
| MCP-01 | A bad `mcp.connect`, such as a `path` that doesn't start with `/` or holds `?`, `#`, `\`, a space, a control character or a `.` or `..` segment, a `protocol_version` that isn't a date or is written through `${...}`, or a header the driver or the identity sets, an invalid header name or one given twice; an empty tool `name` or resource `uri`; and an `mcp.request` whose `method` is empty, written through `${...}`, or is `initialize`, `tools/call` or a notification (a path or header is checked again once values are inserted, an ERROR step) ([mcp](drivers.md#mcp)) | 3 or step |
| MCP-02 | An `mcp.call_tool` on a tool the policy doesn't declare, its name with each `${...}` written `{}`, an `mcp.request` with a method that is neither a read the driver knows nor declared in the policy, and a declared tool or method no step uses | 3 |
| MCP-03 | A bad policy: an unknown key, a `kind` that isn't `act` or `observe`, an act without `targets`, a `destructive` observe, an empty, repeated or malformed target, a tool or method name that is empty, longer than 128 characters or holds a space, a control character or `${...}`, a method name holding `{` or `}`, more than 200 tools or methods, and a method the driver knows or sends itself | 3 |
| MCP-04 | A bad binding: a `base_url` that isn't `http` or `https` or holds a user, query or fragment, no `user_agent`, a bad `ca_bundle` or one for an `http` URL, and a key ending in `_env` | 3 |
| MCP-05 | A path in an mcp step's `expect` or `save` that names a response header with capital letters, since the fact holds header names in lower case, or names `mcp-session-id`, which the fact never holds ([mcp](drivers.md#mcp)) | 3 |
| OIDCSTUB-01 | A wrong `oidcstub.login`: a `client` or `user` that isn't an id or is written through `${...}`, `error` beside `user`, `token_error`, `claims`, `access_token_claims` or `lifetimes`, an `error` or `token_error` code the sim doesn't answer with, a lifetime or `for` out of range, a `sub` claim that isn't text, and `${secret...}` or `${fill(...)}`; a login the sim still refuses when the step runs ([OpenID Connect fakes](drivers.md#openid-connect-fakes)) | 3 or step |
| OIDCSTUB-02, OIDCSTUB-03 | A client or user the sim's configuration doesn't have, and a login on a client that already has an active one | Step |
| OTEL-01 | An `otel.*` read without `trace_id` or a filter that holds `${run.id}` or a saved value | 3 |
| REDIS-01 to REDIS-04 | A bad `key`, `match`, `channels`, `patterns` or `text_contains`, a `redis.keys` match without `${run.id}` or a saved value, a key or channel outside the policy or a policy pattern no step uses, and a bad binding | 3 |
| REDIS-05 | The check that the Redis user can't write or publish, and reaches only the policy's keys and channels; `unproven` lets the run go ahead, and an error stops it | 4 |
| SIM-01 | A stub or wsstub policy's `routes`, or an oidcstub policy's `config`, that isn't a clean path relative to `proctor/` written out, or names a file that isn't there, and for a stub a route's `file` that isn't there beside it; a binding that sets `sim_file`, which Proctor sets (3); a sim that serves another file than the one the policy names, or a stub's sim whose answer files differ from the ones beside it, which fails `proof sim_file` and stops the run (4) ([The file a sim serves](drivers.md#the-file-a-sim-serves)) | 3 or 4 |
| SIM-02 | An http, mcp, browser or ws driver whose `base_url`'s origin answers `GET /__proctor/routes` as a Proctor sim without `sim_target: true` in its policy, which fails `proof not_a_sim` and stops the run, and `sim_target: true` in an authoritative run ([Fakes standing in for the application](drivers.md#fakes-standing-in-for-the-application)) | 4 |
| SQS-01 to SQS-03 | A queue that isn't a policy alias, a bad `max`, and a bad `peek_hold` | 3 |
| SQS-04 | A peek on a queue with a redrive policy | Step |
| STUB-01 | A wrong combination of `stub.fail`'s arguments | 3 |
| STUB-02, STUB-03 | A route the sim's route file doesn't have, and a fault that overlaps an active one | Step |
| TOTP-01 | A `totp.code` without exactly one of `seed` and `uri`, with `algorithm`, `digits` or `period` beside `uri` or as a reference, and a seed or URI that isn't valid base32 of at least 80 bits or an `otpauth://totp/` URI with a supported algorithm, digits and period; a literal is refused during `validate`, a reference when the step runs ([totp](drivers.md#totp)) | 3 or step |
| TOTP-02 | A `totp.code` whose next unused time step starts after the step's deadline, ERROR `timeout` at once | Step |
| WSSTUB-01 | A wrong `wsstub.script`: a frame without exactly one of `json`, `text` and `binary`, `binary` that isn't base64, `refuse` beside `on_open`, `on_message`, `close` or `subprotocols`, a rule without exactly one `match` key or without `reply` or `close`, `{{message.<path>}}` outside a reply of a `match.json` rule, a reserved close code, a reference in a route, duration, code or pattern, and `${secret...}` or `${fill(...)}`; a script the sim still refuses when the step runs ([WebSocket fakes](drivers.md#websocket-fakes)) | 3 or step |
| WSSTUB-02, WSSTUB-03 | A route the sim's route file doesn't have, and a script on a route that already has an active one | Step |
