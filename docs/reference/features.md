# Features

`proctor version --features` lists the features a build has, each with the release that brought it, and `validate` names the lowest release with every feature a specification set uses (see [Requirements](../guides/install.md#requirements)). This page lists every feature with what it means and whether validation finds its use. Keys are described in [Configuration](configuration.md), [Specification format](specifications.md) and [Drivers](drivers.md), and rule IDs in [Rules](rules.md).

The INT-22 column says whether validation sees a use of the feature, so that it counts toward that lowest release, and toward INT-22's refusal of a `requires.proctor` that names an earlier release than the feature's:

- **Yes**: validation sees the use, and names where, because the configuration, the manifest or a specification shows it.
- **Partly**: seen where the use shows before anything runs, as the column says, and not elsewhere. A use seen through the type a driver's fact schema gives a path is found by `validate` and `run`, which start the drivers, and not by an authoritative run refused before it starts them.
- **No**: nothing in the specification set shows the use, because the feature is something Proctor does (a check, a message, a report field, a `proctor diff` change), a command or flag, or a binding key. To keep out a release without it, give `requires.proctor` a release that has it, such as `"0.18.2"`.

| Feature | What it means | INT-22 |
|---|---|---|
| `app_logs` | The application-log check, `app_logs` in `proctor.yaml` (EXE-10) | Yes: `app_logs` |
| `app_logs.allow_none_parsed` | With `app_logs.unparsed: allow`, a scenario none of whose log lines reads under the format isn't ERROR `app_logs_unparsed` by itself | No |
| `app_logs.expect_any_level` | An `expect_logs` entry may name any level, such as `INFO`: one at a level `app_logs.levels` doesn't list only checks that the application writes the line and allows nothing ([Application logs](../guides/specifications.md#application-logs)) | Yes: an `expect_logs` entry at a level `app_logs.levels` doesn't list |
| `app_logs.flush_wait` | `app_logs.flush_wait`, the wait for the application's last log lines | Yes: `app_logs.flush_wait` |
| `app_logs.logfmt` | `app_logs.format: logfmt` reads `key=value` lines | Yes: `format: logfmt` |
| `app_logs.message_object` | An `expect_logs` `message` given as a mapping matches a line whose message field is an object holding those keys, and an OTLP record's map body reads as an object message | Yes: an `expect_logs` `message` that is a mapping |
| `app_logs.message_references` | An `expect_logs` `message` has its references, such as `${run.id}` and saved values, replaced before it is compared | Yes: an `expect_logs` `message` that holds a reference |
| `app_logs.otel` | The binding's `app_logs.otel` reads the application's log from `proctor-sim otel` | No: a binding key |
| `app_logs.redacted` | App-log lines in the report are redacted like the rest of it | No |
| `app_logs.secrets` | A credential or secret Proctor knows in the application's log fails the scenario (`secret_in_app_log`) or the run (`app_log_secrets`) | No |
| `approvals.not_compared` | A scenario that didn't pass on its own isn't compared with its approved transcript or log | No |
| `approve` | The `proctor approve` command | No: a command |
| `approved_logs` | Approved logs: `approved_log: true` and `app_logs.approved` | Yes: `approved_log: true`, `app_logs.approved` |
| `approved_logs.json_paths` | An approved log shows a field, a key inside one or the message at a path `redaction.json_paths` lists as `[redacted]`, as the report's app-log lines do | No |
| `approved_logs.message_redacted` | An approved log shows a key with a sensitive name inside an object message as `[redacted]`, as it does inside a field | No |
| `auth01.validate_types` | Validation refuses an identity type other than `none` or `bearer` (AUTH-01) | No |
| `auth03.distinct_ids` | Identities' `id` and `user_id` values must differ (AUTH-03) | No |
| `auth04.identity_check` | `identity_check` before the first scenario (AUTH-04) | Yes: `identity_check` |
| `auth05.identity_named` | Validation refuses a step without `identity` whose operation can send a credential; a step that sends none names an identity of type `none` (AUTH-05) | No |
| `browser` | The browser driver | Yes: `official: browser` |
| `browser.authenticator` | `browser.authenticator` adds a virtual WebAuthn authenticator to a page, and `browser.credentials` reads its credentials (BROWSER-07) | Yes: a `browser.authenticator` or `browser.credentials` step |
| `browser.clock` | `clock: install` on `browser.open` gives the page a fake clock, which `browser.clock` moves (BROWSER-08) | Yes: `clock` on `browser.open`, a `browser.clock` step |
| `browser.fill_controlled` | `browser.fill` sets a field through the element's own value setter, so a field a framework such as React controls takes the new value instead of keeping the old one | No |
| `browser.localhost` | A launched browser loads a `localhost` `base_url` or origin, which its network gate reaches on the loopback addresses | No: a binding value |
| `browser.navigate` | `browser.navigate` loads a path, or the current page again, in the same handle | Yes: a `browser.navigate` step |
| `browser.origins` | The browser policy's `origins` (BROWSER-06) | Yes: `origins` |
| `browser.role_text_selectors` | `role=` and `text=` selectors, wherever a browser step takes a selector | Yes: a browser `selector`, `wait_for` or `selectors` entry starting with `role=` or `text=` |
| `browser.sim_target` | The browser policy's `sim_target: true`, which lets the page's `base_url` be a Proctor sim (SIM-02, [Fakes standing in for the application](drivers/fakes.md#fakes-standing-in-for-the-application)) | Yes: `sim_target` |
| `browser.storage` | `browser.storage` reads a page's local and session storage and its cookies without their values, and a credential or secret Proctor knows in that storage fails the step (`secret_in_storage`) | Yes: a `browser.storage` step |
| `browser.strict_selectors` | A browser selector that acts on or reads one element must match exactly one: one that matches several is ERROR `query_error`, naming the matches, instead of taking the first; `>> nth=<index>` picks one of several, and `browser.page`'s `counts` counts every match | Partly: a selector ending in `>> nth=<index>`, `counts` on `browser.page` |
| `browser.viewport` | Every page is 1280 by 800, in a `remote_url` browser too | No |
| `browser.wait_for_met` | A `browser.click`'s `wait_for` that isn't met answers `wait_for_met: false`, which the step must expect to be `true` (BROWSER-04), so the step FAILs instead of being ERROR `timeout`; a path the page is already on is met only after the page navigates back to it | Yes: a claim or save on a browser step's `$.wait_for_met` |
| `cassandra` | The cassandra driver: `cassandra.query` runs one CQL `SELECT` on a declared table at the connection's consistency, and the run starts only once the role is proven to read nothing else (DB-04) ([Cassandra checks](drivers/databases.md#cassandra-checks)) | Yes: `official: cassandra` |
| `ci.approval` | The `proctor ci approval` command: whether a GitHub Actions job's pull request head is approved, by a code owner's review or an allowed actor's label after its last push, as JSON for `run --approved-head` ([Approval from GitHub](../guides/ci-github.md#approval-from-github)) | No: a command |
| `ci.approval_cli_files` | `proctor ci approval` also counts each file a cli command's `program` or fixed `args` name that the tested commit changes, protected or not, as INT-23 does, and, when the commit makes no protected change, asks GitHub whether a code owner approved them, one no CODEOWNERS rule covers counting as owned by `proctor.yaml`'s owners, so such a change can be approved ([Approval from GitHub](../guides/ci-github.md#approval-from-github)) | No |
| `ci.approval_label_since_opened` | `proctor ci approval --label` counts only the workflow's runs for the head since the pull request was opened and since its last force push, so a run from an earlier push of the same commit doesn't make a label added before the latest push count ([Approval from GitHub](../guides/ci-github.md#approval-from-github)) | No |
| `ci.approval_team_rules` | `proctor ci approval` counts a file a team owns as approved by GitHub's review decision only when the base branch's rules require code-owner review, at least one approval and dismissal of stale approvals ([Approval from GitHub](../guides/ci-github.md#approval-from-github)) | No |
| `cleanup` | Cleanup steps (EXE-14) | Yes: `cleanup` |
| `cleanup.eventually` | `eventually` on a cleanup step | Yes: `eventually` in `cleanup` |
| `cleanup.expect_one_of` | `expect_one_of` on a cleanup step | Yes: `expect_one_of` |
| `cleanup.guard_handle_closes` | A table row whose handle didn't close counts as a row that didn't pass, so a guard in it doesn't prove a fixed target for a later row's cleanup or the teardown ([Handles](driver-protocol.md#handles)) | No |
| `cleanup.guard_results` | A destructive cleanup act on a fixed target that EXE-09 accepts through a guard is sent after a failure when one of its guards passed and none failed, and its `cleanup_unguarded` message names them | No |
| `cleanup.retry` | `retry` on a cleanup act | Yes: `retry` |
| `cleanup.retry_busy_fails` | A retried cleanup act whose last answer still matches `retry.while` when `within` ends fails, whatever `expect` or `expect_one_of` says of that answer ([Busy answers](../guides/specifications.md#busy-answers-and-other-outcomes)) | No |
| `cleanup.unless_passed` | `unless_passed` on a cleanup step | Yes: `unless_passed` |
| `cli` | The cli driver | Yes: `official: cli` |
| `cli.answer_fits` | A cli answer always fits the driver protocol's 16 MiB message: `stderr_text` is cut sooner when it must be | No |
| `cli.args_line_breaks` | A cli step's argument or `env` value can hold a tab, a line feed or a carriage return, which the request excerpt shows escaped; NUL and other control characters are still refused (CLI-03) | Yes: a cli step's argument that holds one |
| `cli.binding_programs` | A cli command whose `program` is a name the binding's `programs` lists runs that entry's file, not one found on `PATH` ([CLI checks](drivers/programs.md#cli-checks)) | No: a binding key |
| `cli.binding_values` | The cli binding's `values`, the plain value of a variable a command lists in `env`, which the report shows (CLI-02) | No: a binding key |
| `cli.command_timeout_deadline` | A cli step without its own `timeout` waits for its command's policy `timeout` instead of the default call timeout | Yes: a step without `timeout` that runs a command with `timeout` |
| `cli.container` | The cli binding's `container`, `{ name, socket }`: every command runs in a running container through Docker's API, its program checked there, signals and the deadline delivered to its process group inside the container, and a keeper that stops what is left when the driver ends; with `proof sandbox` proven from what Docker reports, it stands in for `wrapper` in authoritative mode (MODE-06) ([Commands in a container](drivers/programs.md#commands-in-a-container)) | No: a binding key |
| `cli.dir_outside_repository` | A cli command's `dir` outside the repository: `${instance.dir}`, a folder below it, or an absolute path | Yes: a command's `dir` that starts with `/` or `${instance.dir}` |
| `cli.env_binding` | A cli command's `env`, each variable's value from the binding's `<NAME>_env` (CLI-02) | Yes: a command's `env` |
| `cli.file_args` | A cli command's `file_args`, the positions of the arguments CLI-04 checks as repository files | Yes: a command's `file_args` |
| `cli.fixed_env` | A cli command's `fixed_env`, variables whose values the policy gives, `PATH`, `HOME` and `TMPDIR` included (CLI-01) | Yes: a command's `fixed_env` |
| `cli.grace` | A cli command's `grace`: its process group gets SIGTERM that long before its deadline (2s by default, never more than half the deadline) and SIGKILL at it, and the fact's `killed` | Partly: a command's `grace`, and a claim or save on a cli step's `$.killed`; not the default grace |
| `cli.literal_args_checked` | With the repository known, at `validate --reuse-instance` and `run`, a cli step argument without `${...}` that names a file a pull request can change is refused before anything is sent (CLI-04) | No |
| `cli.max_commands_200` | A cli policy may declare up to 200 commands, not 100 ([CLI checks](drivers/programs.md#cli-checks)) | No |
| `cli.network_none` | A cli command's `network: none`: it runs without network, enforced by the operating system and checked with a probe, or the run is refused (CLI-06), and the proof `network_none` | Yes: a command's `network` |
| `cli.observe_files_proof` | The cli driver's proof is `observe_files`, which says it covers the program and argument files, not what a program reads or runs beyond them | No |
| `cli.observe_folders` | A folder an `observe` command's argument or step `env` value names must be under the protected root or a `protected_paths` folder, or outside the repository, and not hold the repository (CLI-04) | No |
| `cli.observe_location` | An `observe` program, and every file its arguments name, must be where a pull request can't change it (CLI-04) | No |
| `cli.observe_runners` | An `observe` command whose program is a runner, such as `make`, `npm`, `go` or `python -m`, is refused unless the project file it reads from its working folder is where a pull request can't change it ([CLI checks](drivers/programs.md#cli-checks)) (CLI-04) | No |
| `cli.overflow` | Output past 1 MiB a stream is cut, with `overflow` and `overflow_reason` in the fact | Partly: a claim or save on a cli step's `$.overflow` or `$.overflow_reason` |
| `cli.process_group` | Each command runs in its own process group, stopped at its deadline and when it exits | No |
| `cli.processes` | A cli command's `start: true`, and `cli.start`, `cli.output`, `cli.signal` and `cli.stdin`: a step starts a process, reads its output while it runs, signals it, writes to its stdin and sees it exit; the process group is stopped when the scenario ends (CLI-07), and the proof `processes` | Yes: a command's `start`, a step's `do` |
| `cli.program_instance_dir` | A cli command's `program` can start with `${instance.dir}`, a program in the instance's folder ([CLI checks](drivers/programs.md#cli-checks)) | Yes: a command's `program` that starts with `${instance.dir}` |
| `cli.repository` | Proctor gives the cli driver the repository, the mutant's copy under `mutate` | No |
| `cli.start_close_stdin` | `cli.start` takes `close_stdin: true`, which closes the program's stdin once `stdin` is written ([Processes](drivers/programs.md#processes)) | Yes: `close_stdin` in a `cli.start` step |
| `cli.step_env` | A cli command's `step_env`, the variables a step may set with `with.env`, and a cli step's `env` (CLI-01, CLI-03) | Yes: a command's `step_env`, a cli step's `env` |
| `cli.terminal` | A cli command's `terminal: true`: `cli.start` runs it on a pseudo-terminal of `cols` × `rows`, answering a background-color question with `background`; `cli.stdin` types `text`, `paste` and `keys` into it; `cli.screen` reads the screen a terminal emulator keeps, and `cli.resize` changes its size ([Terminal programs](drivers/programs.md#terminal-programs)) | Yes: a command's `terminal`, and `cli.screen` and `cli.resize` steps |
| `cli.unused_entries` | Every declared command must be used by a step (CLI-01) | No |
| `cli.validate_programs` | `validate` refuses a cli program under the protected root that isn't in the repository, one under a protected folder that isn't an executable regular file (CLI-01), and an `observe` program in the unprotected tree (CLI-04) | No |
| `cli.wrapper` | The cli binding's `wrapper`, the program every command runs through, refused inside the checkout in authoritative mode (MODE-01), and the proof `wrapper` | No: a binding key |
| `compose` | The compose driver: `<name>.run` runs a one-shot job of a Compose service of the environment, in the image the binding pins, only with settings that keep it in its container (COMPOSE-03), with the proofs `job_container` and `pinned_image` ([Compose jobs](drivers/programs.md#compose-jobs)) | Yes: `official: compose` |
| `compose.no_new_privileges` | A job's service may set `no-new-privileges` in any form Docker accepts, `:false` included, and the job runs with exactly one `no-new-privileges:true`, instead of Compose refusing two equal entries (COMPOSE-03) | No |
| `compose.outputs` | A compose job's `outputs` and the binding's `outputs_dir`, refused inside the checkout in authoritative mode (MODE-01): after the job exits, the driver copies those files and folders out of its container, regular files and folders only, for the fs driver to read, and the fact's `outputs_folder` and `outputs` ([Job outputs](drivers/programs.md#job-outputs)) | Yes: a job's `outputs` |
| `compose.processes` | A compose job's `start: true`, and `<name>.start`, `<name>.output` and `<name>.signal`: a step starts a job, later steps read its output while it runs, signal it and see it exit, and the container is stopped and removed when the scenario ends (COMPOSE-05), and the proof `processes` ([Started jobs](drivers/programs.md#started-jobs)) | Yes: a job's `start`, a step's `do` |
| `db04.owns_any_object` | The postgres driver refuses a verification role that owns any object (DB-04) | No |
| `db09.read_queries` | Validation refuses a mysql or postgres query that isn't one read, such as one that starts with another keyword, writes, locks rows or holds a second statement (DB-09) | No |
| `desktop` | The desktop driver: keys, typing, sound into a virtual microphone, the clipboard, windows and their text through AT-SPI, in an X11 session reached through the binding's `wrapper` ([Desktop checks](drivers/desktop.md)) | Yes: `official: desktop` |
| `desktop.focus_past_cut` | When `desktop.text`'s tree is incomplete and no node it read has the keyboard, it looks on past where the walk stopped in an active window, and fails rather than answer `null` when it can't tell; a node it couldn't read makes the tree incomplete (`overflow`) ([Desktop checks](drivers/desktop.md)) | No |
| `desktop.image_restart` | The [desktop image](drivers/desktop.md#the-desktop-image)'s entry point removes the X server's lock and socket, the session bus's socket and PulseAudio's runtime folder an earlier session left, so a container stopped and started again gets a new session | No |
| `desktop.text_cuts` | `desktop.text` marks a node's text cut at 65,536 characters, and the joined `text` when one was cut or the walk stopped early, with `text_truncated`, and reports a walk that stopped before the end of the tree as `overflow` with `overflow_reason` ([Desktop checks](drivers/desktop.md)) | Partly: a claim or save on a desktop step's `$.overflow` or `$.overflow_reason` |
| `diff.added_assertions` | An assertion added to a step both commits have is listed with the other changes as `(not asserted) -> <value>` | No |
| `diff.added_entry_keys` | An added or removed cli command, compose job or lambda function shows every key, `timeout`, `start` and `network` included, under `driver_policy_changed` | No |
| `diff.added_steps` | `proctor diff` lists every added scenario, table row and step under `Added steps` | No |
| `diff.approval_refreshed_with_code` | `proctor diff` lists `approval_refreshed_with_code` for an approved transcript or log changed or removed beside a change outside the protected tree | No |
| `diff.authoritative_changes` | An authoritative run prints each changed scenario, action and expectation and each moved assertion as `SCENARIO`, `CHANGED` and `MOVED` lines, and its job summary lists them, up to 200 | No |
| `diff.bindings` | `proctor diff` compares bindings: `binding_target_changed` and `binding_identity_changed` | No |
| `diff.brief` | `proctor diff --brief`: one `PROCTOR WEAKENING:` line per weakening, one `PROCTOR NOTE:` line per piece of information and a count line, only the notes when no protected file changed, or nothing when there is neither ([Brief output](diff.md#brief-output)) | No: a flag |
| `diff.cleanup_outcomes` | `proctor diff` lists `cleanup_outcome_added` | No |
| `diff.condition_weakened` | `proctor diff` lists `condition_weakened` for a `dynamodb.update` or `dynamodb.delete` step whose `condition` was removed or loosened | No |
| `diff.consistency_weakened` | `proctor diff` lists `consistency_weakened` for a cassandra connection whose `consistency` became weaker, and `consistency_raised` with the driver changes for one that became stronger | No |
| `diff.covered_by_literal` | A removed assertion counts as covered by an `equal` on a value holding it only when that `equal` fixes the same value at its path ([`proctor diff` kinds](diff.md#proctor-diff-kinds)) | No |
| `diff.detects_proctor` | `proctor diff` lists, as information and never as a weakening, each changed file outside the protected paths whose added lines name Proctor or the `user_agent` a binding gives a driver (`detects_proctor`, [Information](diff.md#information)), also when no protected file changed | No |
| `diff.driver_command_changed` | `proctor diff` lists `driver_command_changed` for a repository driver's changed `command` | No |
| `diff.driver_folders_once` | A change in a repository driver's folder is listed once, as `driver_source_changed`, never also as `environment_script_changed` when a file the environment scripts lead to names the folder ([Diff](diff.md)) | No |
| `diff.driver_image_changed` | `proctor diff` lists `driver_image_changed` for a repository driver's changed `image`, and `driver_image_removed` with the driver changes for one removed | No |
| `diff.driver_scope_widened` | `proctor diff` lists `driver_scope_widened` for a table, collection, key or channel pattern, topic, consumer group, exchange, queue or alias added to what an official database or message driver may reach, and `driver_scope_narrowed` with the driver changes for one removed | No |
| `diff.driver_source_changed` | `proctor diff` lists `driver_source_changed` for a changed file in a repository driver's folder, `drivers/<name>/` beside `proctor.yaml` | No |
| `diff.driver_timeout_longer` | `proctor diff` lists `driver_timeout_longer` for a longer cli command or lambda function, cassandra, mongodb, mysql or postgres connection, or sqlite database `timeout` | No |
| `diff.duplicate_ids` | A scenario, case or step id that appears more than once on one side is `not_analysed`, naming both places | No |
| `diff.environment` | `proctor diff` lists `environment_changed` and `environment_script_changed` | No |
| `diff.environment_once` | `proctor diff` lists a change to an environment file that another weakening already lists, such as `workflow_changed`, `codeowners_changed` or `sim_response_changed`, only there ([Bindings, the environment and the gates](diff.md#bindings-the-environment-and-the-gates)) | No |
| `diff.environment_variables` | `proctor diff` follows a path an environment file names after a variable, such as `"$here/../environments/compose.yaml"` or `"$(dirname "$0")/../app.env"` | No |
| `diff.expect_logs_narrowed` | `proctor diff` doesn't list an `expect_logs` mapping that holds every key of an earlier one, with equal values, as `log_error_allowed` | No |
| `diff.folders` | `proctor diff --base-dir DIR --head-dir DIR` | No: a flag |
| `diff.github_event` | `proctor diff --github-event`: the base from the GitHub Actions job's event ([The GitHub event](../guides/ci-github.md#the-github-event)) | No: a flag |
| `diff.identities` | `proctor diff` lists `identity_type_changed` and `step_identity_changed`, and not an identity renamed with every step that used it | No |
| `diff.moved_pacing` | An assertion that moved to another step is compared with that step's `timeout`, `wait` and `repeat`, so a longer one or `check: last` there is the weakening it is on the same step | No |
| `diff.network_allowed` | `proctor diff` lists `network_allowed` for a cli command that lost `network: none` | No |
| `diff.none_removed` | `proctor diff` pairs assertions by matcher and path, so a removed `none` beside an `any` or `count` already on its path is `assertion_removed`, not `assertion_weakened` | No |
| `diff.observation_changed` | `proctor diff` lists `observation_changed` for a changed `with`, or a changed or removed saved value, on a step that reads ([What a step reads](diff.md#what-a-step-reads)) | No |
| `diff.observation_on` | `proctor diff` lists `observation_changed` for a changed `on` on a step that reads ([What a step reads](diff.md#what-a-step-reads)) | No |
| `diff.placement` | `proctor diff` lists `group_left` and `place_changed` | No |
| `diff.policy_paths` | `proctor diff` lists each changed path of a driver's policy, with its old and new values, under `driver_policy_changed` | No |
| `diff.protection_narrowed` | `proctor diff` lists `protection_narrowed` for a narrowed `protected_paths` or a changed `protected_owners` | No |
| `diff.redaction_added` | `proctor diff` lists `redaction_added` | No |
| `diff.saved_value_expected` | `proctor diff` lists an expected value that became a reference to a saved value as `assertion_weakened` | No |
| `diff.scenario_kills_no_mutant` | With a mutants file, `proctor diff` lists each added scenario or table case no mutant names in `killed_by` as information, never as a weakening ([Information](diff.md#information)) | No |
| `diff.scenario_name` | A scenario or table whose `name` changed is listed with the other changes as `name` | No |
| `diff.scenario_order` | `proctor diff` lists reordered scenarios | No |
| `diff.sim_ai_routes` | `proctor diff` compares a `proctor-sim http` route's `match.anthropic` and `match.openai` (a tool, prompt or system condition dropped or loosened is `sim_route_match_widened`) and its `respond.anthropic` and `respond.openai` answers (`sim_response_changed`) | No |
| `diff.sim_body_paths` | `proctor diff` compares a `proctor-sim http` route's `match.body_paths`: a path dropped or a condition loosened is `sim_route_match_widened` | No |
| `diff.sim_file_bound` | `proctor diff` reads which sim file a fake's policy `file` names: `sim_file_unbound` when the policy stops naming one, `sim_file_bound` with the driver changes when it starts or names another, and the files it names compared as that sim's files ([Simulator route files](diff.md#simulator-route-files)) | No |
| `diff.sim_grpc_routes` | `proctor diff` compares `proctor-sim grpc` route files route by route: `sim_route_removed`, `sim_route_match_widened`, `sim_response_changed` and `sim_redact_widened`, a changed `.proto` file the route file lists included | No |
| `diff.sim_mail` | `proctor diff` compares `proctor-sim mail` configurations user by user: `sim_user_changed`, `sim_redact_widened`, and `sim_user_added` and `sim_user_removed` with the other changes | No |
| `diff.sim_oidc` | `proctor diff` compares `proctor-sim oidc` configurations: `sim_user_changed`, `sim_client_widened`, `sim_lifetime_longer` and `sim_redact_widened` | No |
| `diff.sim_route_answers_app` | `proctor diff` lists `sim_route_answers_app` for an added or changed sim route that could answer what a step sends to the application | No |
| `diff.sim_routes` | `proctor diff` compares `proctor-sim http` route files route by route: `sim_route_removed`, `sim_route_match_widened`, `sim_response_changed` and `sim_redact_widened` | No |
| `diff.sim_target_allowed` | `proctor diff` lists `sim_target_allowed` for an http, mcp, browser, ws, grpc or lambda driver whose policy gained `sim_target: true` | No |
| `diff.sim_ws_routes` | `proctor diff` compares `proctor-sim ws` route files route by route, as it compares `proctor-sim http` ones | No |
| `diff.split` | `proctor diff` lists a manifest entry gaining `split` as a weakening (`split_enabled`) | No |
| `diff.start_allowed` | `proctor diff` lists `start_allowed` for a cli command or a compose job that gained `start: true` | No |
| `diff.step_order` | A step or fixture step that now runs before or after another of its phase it ran the other way round is `step_reordered`; a table row whose place changed is `reordered`, and a setup step that became a verification step a `phase` change | No |
| `diff.unprotected_environment_files` | `proctor diff` lists, as information and never as a weakening, each changed file outside the protected paths that a protected environment file names by its own path (`unprotected_environment_file`, [Information](diff.md#information)), also when no protected file changed | No |
| `diff.waiver_reason_changed` | `proctor diff` lists every added waiver as `rule_waived` and a changed waiver reason as `rule_waiver_changed`, a weakening, for every rule ([proctor diff kinds](diff.md#proctor-diff-kinds)) | No |
| `diff.weakenings_first` | `proctor diff` prints the weakenings first | No |
| `diff.workflows` | `proctor diff` lists `workflow_changed` and `codeowners_changed` | No |
| `diff.working_tree` | `proctor diff --base REV --working-tree` compares the merge base of `REV` and `HEAD` with the working tree, uncommitted and untracked files included ([Comparing with the working tree](diff.md#comparing-with-the-working-tree)) | No: a flag |
| `docker` | The docker driver | Yes: `official: docker` |
| `docker.volume_socket` | The docker driver reads a Docker socket reached through a bind or a local bind volume as `docker_socket` | No |
| `drivers.args_object` | A step without `with` sends a driver `{}`, not `null`, when its operation's `args_schema` refuses `null` and accepts an object ([Repository drivers](driver-protocol.md#what-a-driver-gets)) | No |
| `drivers.authoritative_command` | An authoritative run, and a rehearsal, starts a repository driver the base gives no `image` from the base commit's folder, running the base's `command` on this machine in its own process group with a new `HOME` and `TMPDIR`; the report's `drivers[].host_program` names the program it started, and only a driver the base doesn't have is NOT_RUN `driver_not_in_base` ([In authoritative mode](../guides/repository-drivers.md#in-authoritative-mode)) | No |
| `drivers.command` | Repository drivers run by `command` from their folder `drivers/<name>/` beside `proctor.yaml` ([Repository drivers](../guides/repository-drivers.md)) | Yes: `command` |
| `drivers.compute` | An operation of kind `compute`, which only calculates a value from its arguments and the clock: its steps need no expectation, may stand in setup, and are never an act's state check ([Compute](../concepts.md#acts-observations-and-state-checks)); a repository driver's `operations` may name it | Yes: `compute` in a repository driver's `operations` |
| `drivers.crash_stderr` | A driver that stops or breaks the protocol before it answers has one line of its stderr, such as a `panic:` line, scrubbed and cut at 240 bytes, at the end of the message ([Step timeouts](../guides/specifications.md#step-timeouts)) | No |
| `drivers.docker_env` | A repository driver's `command` on this machine gets Docker's `DOCKER_HOST`, `DOCKER_CONTEXT`, `DOCKER_CONFIG`, `DOCKER_CERT_PATH`, `DOCKER_TLS_VERIFY` and `XDG_RUNTIME_DIR` besides `PATH`, `HOME` and `TMPDIR` ([A command on this machine](../guides/repository-drivers.md#a-command-on-this-machine)) | No |
| `drivers.home_cache` | A repository driver in its image has one `HOME` for the whole run, kept between local runs, `validate`, `mutate`, `approve` and `drivers pin` in this user's cache folder, never in an authoritative run, and `proctor drivers clean` empties them ([The container](../guides/repository-drivers.md#the-container)) | No |
| `drivers.image` | A repository driver's `image`, pinned by digest: the runtime its `command` runs in, or the whole driver without `command`; an authoritative run starts the driver in the base commit's image, with the base commit's folder mounted ([Repository drivers](../guides/repository-drivers.md)) | Yes: `image` |
| `drivers.image_close_grace` | A driver in its image has 10 s after `shutdown` to exit, and its container is removed after `docker run` ends, so Docker's teardown doesn't count against it | No |
| `drivers.image_pin` | The `proctor drivers pin` command, which resolves each image's tag to its digest, checks that the driver starts in it, and writes the digest ([Pinning](../guides/repository-drivers.md#pinning)) | No: a command |
| `drivers.in_images` | `--drivers-in-images` on `run`, `validate`, `mutate` and `approve` runs each repository driver's command in its image, as an authoritative run does | No: a flag |
| `drivers.kind_once` | The `Drivers:` list names an official driver's kind once, as `<name>  official <version>`, or `<name>  official <kind> <version>` when the name differs from the kind ([Terminal output](reports.md#terminal-output)) | No |
| `drivers.missing_binding` | A driver the binding gives no `drivers.<name>` and that answers `ready` with `not_configured` is refused before anything runs (exit 3), and `not_configured` ends the readiness wait at once ([Command reference](cli.md)) | No |
| `drivers.open_on_as` | A call's `open` is true for every step that names `as` on an operation that opens a handle, not only a `handle_optional` one | No |
| `drivers.own_session` | Each driver runs in a session of its own, so a program a driver starts has no controlling terminal, also when `proctor run` was started from one ([Processes](drivers/programs.md#processes)) | No |
| `drivers.process_group` | A driver's child processes are stopped with it, and a driver in a container has its container removed | No |
| `drivers.protocol_version` | A driver that speaks another protocol version than this build's is refused when it starts, before any step, with a message naming both versions and how to update it (INT-24, [Versions](driver-protocol.md#versions)) | No |
| `drivers.repository_from_base` | Authoritative mode runs repository drivers from the base commit: its folder, `command`, `image` and `operations` | No |
| `drivers.restart` | A driver stopped after it overran its deadline or crashed is started again before the next scenario | No |
| `drivers.restart_at_close` | A driver that stopped while Proctor closed a handle after the scenario's steps is named at the close, as `<scenario>/close <handle>`, in `restarts[].after` and the terminal, not at the scenario's last step, and the handle's close message says whether it was started again ([Step timeouts](../guides/specifications.md#step-timeouts)) | No |
| `drivers.schema_lengths` | A driver's schemas may use `minLength`, `maxLength`, `minItems` and `maxItems` | No |
| `drivers.secret_args` | An operation lists the arguments that take a secret in `secret_args`, and `${secret.<name>}` anywhere else in `with` is refused for every driver (AUTH-07) ([Where a secret may stand](specifications.md#where-a-secret-may-stand)) | No: a driver's `hello` field and a check |
| `drivers.start_ms` | How long each driver took from starting to its answer to `hello`, the slowest of the run's starts, in the report's `drivers[].start_ms`, on the `Drivers:` line, which gives each fact once, and in `drivers pin` ([What runs where](../guides/repository-drivers.md#what-runs-where)) | No |
| `drivers.start_timeout` | `--start-timeout`, the time a driver has to start and answer `hello`, 3 minutes unless given, apart from the call timeout | No: a flag |
| `drivers.stopped_at_end` | A driver that stopped when no scenario ran after it is named, with where it stopped, in the report's `stopped_at_end` and a terminal line ([Reports](reports.md)) | No |
| `dynamodb.delete` | `dynamodb.delete`, a destructive act on one item by its whole key, with an optional `condition` ([DynamoDB updates and deletes](drivers/aws.md#dynamodb-updates-and-deletes)) | Yes: `dynamodb.delete` |
| `dynamodb.sets` | DynamoDB sets written and read as `{ $ss: [...] }`, `{ $ns: [...] }` and `{ $bs: [...] }` instead of lists (DDB-05) | Partly: a dynamodb step's `with`, expectation or save that names `$ss`, `$ns` or `$bs`; not a claim that relies on a set reading as an object without naming its key |
| `dynamodb.update` | `dynamodb.update`, a destructive act that writes and removes attributes of one existing item, with an optional `condition` (DDB-04) | Yes: `dynamodb.update` |
| `env.commands` | `proctor env up`, `env down` and `env status`: an instance of the environment that stays up between runs ([Keep an environment up](../guides/environments.md#keep-an-environment-up)) | No: a command |
| `env.json` | `proctor env up`, `env down` and `env status` take `--json` ([Reports](reports.md#the-env-report)) | No: a flag |
| `env08.environment_required` | A local `run` refuses a configuration without `environment` (ENV-08) | No |
| `environment` | `environment`: `proctor run` starts and stops the environment with your scripts (ENV-01) | Yes: `environment` |
| `environment.checkout` | `PROCTOR_CHECKOUT`, the checkout under test, for `prepare`, `up` and `down`, which in an authoritative run don't run in it | Partly: an `environment` script, or a `.sh` file under `proctor/` one names, whose text names `PROCTOR_CHECKOUT` ([Requirements](../guides/install.md#requirements)) |
| `environment.prepare` | `environment.prepare`, a script run once before the instances start | Yes: `environment.prepare` |
| `environment.shared_dir` | `PROCTOR_SHARED_DIR`, the checkout's folder that stays from run to run, for `prepare`, `up` and `down` | Partly: an `environment` script, or a `.sh` file under `proctor/` one names, whose text names `PROCTOR_SHARED_DIR` ([Requirements](../guides/install.md#requirements)) |
| `exe01.driver_repeats_dropped` | A driver's problem that repeats one of EXE-01's `args_schema` problems word for word isn't reported twice | No |
| `exe03.answer_claims` | A 2xx http step must claim what the response holds, on its body or a header; `absent`, `excludes`, `differs`, `present` of the whole body, a `matches` every short text meets and claims on `$.status` don't count (EXE-03) | No |
| `exe03.count_twins` | Validation refuses a `count` with `is: 0`, naming `none`, and one with an empty `where`, naming `length` (EXE-03) | No |
| `exe03.empty_list_claims` | Validation refuses a claim that needs an element of a list the same step says is empty (`length` 0 or `equal` to `[]`): an `any`, a `count` above 0, a matcher through an element, or an `absent` whose parent is an element (EXE-03, [Matchers](specifications.md#matchers)) | No |
| `exe03.equal_pinned` | Validation refuses a claim on a path whose value `equal` fixes, when that value fails the claim, so the step can never pass, or meets it, so the claim checks nothing `equal` doesn't: `differs`, `contains`, `matches`, `excludes`, `keys`, `length`, `unordered`, `at_least` and `at_most` (EXE-03) | No |
| `exe03.no_body` | `absent: ["$.body", "$.body_text"]` checks that a response has no body; either path alone is refused (EXE-03) | No |
| `exe07.absence_ties` | An earlier identical read before the act ties a later one when one says a thing isn't there (`absent`, an empty list or a `none` claim) and the other that it is (any matcher on the path, a list holding an element, or an `any` or `count` that requires what the `none` forbids) ([Reads tied to the act](specifications.md#reads-tied-to-the-act)) | No |
| `exe07.handle_ties` | A read of what has arrived on a handle (`accumulates`) that a step of the scenario opened at or before an act is tied to the act ([Reads tied to the act](specifications.md#reads-tied-to-the-act)) | No |
| `exe07.no_state_change` | An official driver can say an act changes no state, so it needs no state check (EXE-07) | No |
| `exe07.open_before_act` | A read of what has arrived on a handle, such as `ws.messages`, counts as an act's state check only when the step that opened the handle comes before the act, or is the act ([State checks across drivers](specifications.md#state-checks-across-drivers)) | No |
| `exe07.started_handle` | A read of what has arrived on a handle whose opening operation starts what sends to it (`starts_source`), such as `cli.output` after `cli.start`, counts as the state check of an act before the opening step too ([State checks across drivers](specifications.md#state-checks-across-drivers)) | No: a driver's `hello` field and a check |
| `exe07.tied_reads` | A read counts as an act's state check only when it is tied to the act: by `${run.id}`, a `${uuid.<label>}`, a saved value, a value the act sends or an identity value in its target, a handle the act opened, or an earlier identical read that expected something else ([Reads tied to the act](specifications.md#reads-tied-to-the-act)) | No |
| `exe07.whole_value_ties` | A `contains` text or a `matches` pattern ties a read to an act through a text the act sends only when it holds the whole text; one that holds only part of it ties the read only when an earlier identical read before the act expected something else there, so a FIX-05 waiver no longer lets a read that checks part of the value count as the act's state check ([Reads tied to the act](specifications.md#reads-tied-to-the-act)) | No |
| `exe09.related_guard` | Only an earlier read of the same or a related target guards a destructive request (EXE-09) | No |
| `exe09.relation_guard` | A read on another driver guards a destructive act when a relation names the act's target as written and the read's target ([Guards across drivers](specifications.md#guards-across-drivers)) | Yes: a destructive step that only such a read guards, found by `validate` and `run`, which start the drivers |
| `exe09.waivers_guard_nothing` | A waived destructive request guards no later one (EXE-09) | No |
| `exe11.fact_paths` | Expectation and save paths are checked against each operation's fact schema (EXE-11) | No |
| `exe13.every_expectation` | One path written in two spellings is refused, and paths are compared in one spelling, in each `expect_one_of` expectation, in `retry.while`, in invariants and in fixture steps too, as in `expect` (EXE-13) | No |
| `exe15.busy_outcomes` | Validation refuses a retried cleanup step whose every accepted answer also matches `retry.while`, so the step can never pass, and an `expect_one_of` expectation that accepts only such answers (EXE-15) | No |
| `fake` | The fake driver: one driver per fake, with policy `mode` (`http`, `ws`, `grpc`, `oidc`, `mail`, `ses`, `custom` or `spy`), `received` reading what the fake recorded and the mode's faults and answers ([Fakes](drivers/fakes.md#the-fake-driver)) | Yes: `official: fake` |
| `fake.address_case` | In modes `mail` and `ses`, `where` compares address fields without regard to case ([Reading what a fake received](drivers/fakes.md#reading-what-a-fake-received)) | No |
| `fake.cut_records_counted` | A `received` read counts and lists an entry that was cut, so `$.count` and `length` are judged; only an entry whose place in the read rests on what was cut sets `overflow` ([Reading what a fake received](drivers/fakes.md#reading-what-a-fake-received)) | No |
| `fake.file` | Modes `custom` and `spy` read an append-only JSONL file, bound as `file`, or as `folder` with each read's `with.file` ([Reading a JSONL file](drivers/fakes.md#reading-a-jsonl-file)) | Yes: a fake of mode `custom` or `spy` |
| `fake.received` | `received` takes `after`, `where` and `text_contains`, and answers `count`, `entries`, `unmatched`, `last_seq`, `partial_bytes`, `overflow` and `overflow_reason` in every mode ([Reading what a fake received](drivers/fakes.md#reading-what-a-fake-received)) | Yes: a `received` step on a fake |
| `fake.respond_keep` | `respond` takes `then: keep`, which repeats the last answer until the scenario ends ([Answer sequences](drivers/fakes.md#answer-sequences)) | Yes: `then: keep` on a `respond` step |
| `fake.secret_scan` | A credential or secret Proctor knows in an entry a `received` step reads FAILs the step with reason `secret_sent_to_fake`, in every mode, a spy's `argv` included ([Secrets sent to a fake](drivers/fakes.md#secrets-sent-to-a-fake)) | No |
| `fake.text_cut_marks` | In modes `mail` and `ws`, a cut text has its own mark, an email's `text_truncated` and `html_truncated` and an attachment's and a message's `text_truncated`, so a text claim on it fails ([Cut text](specifications.md#cut-text)) | Partly: a claim or save on a fake entry's `text_truncated` or `html_truncated` |
| `files.no_version` | `proctor.yaml`, the manifest and specifications have no `version` key ([Configuration keys](configuration.md#configuration-keys)) | No: a Proctor without it refuses a file without `version` |
| `fix04.cause_interrupted` | An ERROR an interrupt caused has cause `interrupted` | No |
| `fix05.empty_before` | FIX-05 doesn't apply to a written value that the same read, made before the act, rules out with an empty list: `length` 0, `length: { at_most: 0 }` or `equal` to `[]` on the list the value is claimed in or under ([Values an earlier run left](specifications.md#values-an-earlier-run-left)) | No |
| `fix05.form_patterns` | A `matches` pattern counts as expecting a written value only when text every match must hold is part of the value, so a pattern such as `[0-9]{6}` doesn't ([Values an earlier run left](specifications.md#values-an-earlier-run-left)) | No |
| `fix05.handle_inputs` | For a read `on` a handle, FIX-05 counts the inputs of the step that opened the handle as the read's own | No |
| `fix05.positive_claims` | FIX-05 counts only a claim that an earlier run's data could pass as matching a written value: a value in a `none` claim doesn't count, since that data can only fail it ([Values an earlier run left](specifications.md#values-an-earlier-run-left)) | No |
| `fix05.run_scoped_reads` | FIX-05 doesn't apply when the step that matches a written value has `${run.id}` or a saved value in its inputs, and its message names the step that takes the waiver | No |
| `fix05.scoped_elements` | FIX-05 doesn't apply to an expected value inside an element or object that `${run.id}` or a saved value picks out: another key of the same claim, a filter on its path, or an `equal` on a field beside it | No |
| `fixtures` | `fixtures.steps` in `proctor.yaml`, run once per environment instance before the first scenario, whose saves every scenario and invariant of the instance uses as `${fixture.<name>}`, and a minted identity a fixture saves the credential of; the report's `fixtures` and the NOT_RUN reason `fixture_failed` (FIX-09, [Fixtures](../guides/specifications.md#fixtures)) | Yes: `fixtures` |
| `fixtures.refresh` | `fixtures.refresh`: a fixture step that saved a JWT credential runs again between scenarios when the credential nears its `exp`, and the NOT_RUN reason `fixture_refresh_failed` (FIX-10) | Yes: `fixtures.refresh` |
| `fs` | The fs driver, read-only file checks inside named roots, never following a link ([File checks](drivers/programs.md#file-checks)) | Yes: `official: fs` |
| `fs.container` | The fs binding's `container`, `{ name, socket }`: the roots are folders in a running container, read through Docker's archive API without a mount ([Files in a container](drivers/programs.md#files-in-a-container)) | No: a binding key |
| `fs.folder_type` | The fs driver reports a folder's `type` as `folder`, not `dir`; `type` is `file`, `folder`, `symlink` or `other` ([File checks](drivers/programs.md#file-checks)) | No |
| `fs.tree_after` | `fs.tree` takes `after`, a path, and lists only the entries that sort after it, and its fact gives `last_path` to save as the mark ([File checks](drivers/programs.md#file-checks)) | Yes: `after` in an `fs.tree` step |
| `grpc` | The grpc driver: `grpc.call` calls unary and streaming methods of a gRPC API that `.proto` files inside `proctor/` define, with the policy declaring what each method reads or changes ([grpc](drivers/apis.md#grpc)) | Yes: `official: grpc` |
| `grpc.health` | The grpc policy's `health`, which waits for `grpc.health.v1.Health/Check` to answer `SERVING` | Yes: `health` |
| `grpc.sim_target` | The grpc policy's `sim_target: true`, which lets `target` be a Proctor sim (SIM-02) | Yes: `sim_target` |
| `http.binding_headers` | `headers` and `secret_headers` in the http binding, sent on every request of the driver, the secret ones from `<key>_env` and hidden everywhere | No: the binding |
| `http.body_base64` | `body_base64` on an http step (HTTP-14) | Yes: `body_base64` |
| `http.body_file` | `body_file` on an http step (HTTP-14) | Yes: `body_file` |
| `http.body_fill` | `body_fill` on an http step (HTTP-14) | Yes: `body_fill` |
| `http.body_fill_fast` | `body_fill` is sent in 32 KiB tiles and hashed while it is sent, within the call's deadline | No |
| `http.body_invalid_fails` | Every assertion on `$.body` fails when the body claims to be JSON but isn't (HTTP-10) | No |
| `http.body_truncated` | `$.body_text` keeps the first 64 KiB of a body, `$.body_truncated` says whether it was cut, and a claim on a cut text fails (HTTP-13) | Partly: a claim or save on an http step's `$.body_truncated` |
| `http.ca_bundle` | `ca_bundle` in the http binding: an `https` `base_url` trusts only the CA certificates of that PEM file | No: the binding |
| `http.cookies` | Cookie jars, `as` or `on` on `http.request` | Yes: `as`, `on` |
| `http.destructive` | The http policy's `destructive` entries | Yes: `destructive` |
| `http.frames_fit` | An `http.frames` or `ws.messages` answer always fits the driver protocol's 16 MiB message | No |
| `http.open_post` | `method: POST` and a body on `http.open` | Yes: `method` or a body on `http.open` |
| `http.reads` | The http policy's `reads` entries (HTTP-11) | Yes: `reads` |
| `http.reads_body` | `body` on an http policy `reads` entry, matched against a step's JSON body by field (HTTP-11) | Yes: `body` on a `reads` entry |
| `http.replay_cookie` | `replay_cookie` on an http step sends a cookie's earlier value from its jar | Yes: `replay_cookie` |
| `http.set_cookies` | The http fact's `set_cookies`, each cookie's attributes without its value | Yes: a claim or save on `$.set_cookies` |
| `http.shows` | `shows` in the http policy or on a `reads` entry | Yes: `shows` |
| `http.sim_target` | The http policy's `sim_target: true`, which lets `base_url` be a Proctor sim (SIM-02) | Yes: `sim_target` |
| `http.stream` | Streams, `http.open` and `http.frames` (HTTP-15) | Yes: `http.open`, `http.frames` |
| `http.timing` | `timing: true` on an http step adds `$.duration_ms`, the time to the response's last byte | Yes: `timing`, `$.duration_ms` |
| `http.trace` | `trace: true` sends a `traceparent`, and the fact has `trace_id` | Yes: `trace`, `$.trace_id` |
| `http.unused_entries` | Every `reads`, `shows` and `destructive` entry must be used by a step (HTTP-12) | No |
| `http.virtual_hosts` | `host` on an http step, matched against the binding's `virtual_hosts` (HTTP-05) | Yes: `host` |
| `http08.full_path` | HTTP-08's message for a header path with capital letters gives the whole path to write instead, such as `$.headers.location[0]` for `$.headers.Location[0]` | No |
| `http09.whole_lists` | HTTP-09 judges every claim about a whole list on an http read (`length`, `unordered`, `count` and an `equal` holding a list), and only `${run.id}`, a `${uuid.<label>}` or a saved value in the path, query, `host` or body scopes the read ([http](drivers/apis.md#http)) | No |
| `identities.minted` | An identity with `minted: true`, whose bearer credential is the value a step of the scenario or table row saves with `secret: true` and `credential_for` (AUTH-08), and the report's `action.credential_from` | Yes: `minted`, `credential_for` |
| `init` | The `proctor init` command | No: a command |
| `init.environment` | `proctor init` writes `proctor/env/up.sh` and `down.sh` and `environment` in `proctor.yaml` | No: a command |
| `instance.dir` | `${instance.dir}` in steps, expectations, invariants and a cli command's `program`, `dir`, `args` and `fixed_env`, and the folder Proctor makes for it in a run that starts no instance | Yes: the reference in any of those |
| `instance.fixed_width` | An instance's name and folder hold its number in two digits, `shop-01` and `<name>/01/`, so `${instance.name}` and `${instance.dir}` keep their length from instance 1 to 64 ([Instance names and folders](../guides/environments.md#instance-names-and-folders)) | No: the form of a value Proctor makes |
| `instance.values` | `${instance.index}` and `${instance.name}` | Yes: either reference |
| `int02.fixtures_id` | Validation refuses a scenario or case id `fixtures` in any letter case, the name the fixtures run under (INT-02) | No |
| `int02.table_ids` | Validation refuses a table id that isn't a letter or digit followed by up to 127 letters, digits, `.`, `_` or `-` (INT-02) | No |
| `int03.configuration_error` | A run stopped by an invalid configuration reports every scenario NOT_RUN `configuration_error` | No |
| `int03.not_started` | A scenario left without a result is NOT_RUN `not_started`, an integrity violation (INT-03) | No |
| `int05.run_unlisted` | A local `run` and `mutate` refuse an unlisted YAML file under `proctor/` (INT-05) | No |
| `int05.validate_unlisted` | `validate`, and `validate --commit` in the commit, refuse an unlisted YAML file under `proctor/` (INT-05) | No |
| `int09.merge_base` | Authoritative mode checks the merge base and the test merge's parents (INT-09) | No |
| `int11.not_found_cause` | INT-11's message for GitHub's HTTP 404 says whether the base has no CODEOWNERS file or GitHub can't see the repository or commit | No |
| `int13.folder_entry_slash` | Validation, and an authoritative run, refuse a `protected_paths` entry without a trailing `/` that names a folder, which would protect nothing in it (INT-13) | No: a check |
| `int14.validate` | `validate` reports INT-14 for the working tree's Git attributes, and `validate --commit` for the commit's | No |
| `int15.every_problem` | Each problem in a YAML file Proctor reads is a finding of its own with its line, so one `validate` lists every unknown key, value of the wrong kind, anchor, alias, explicit tag, merge key and duplicate key in a file, a YAML syntax error names the line where reading stopped, and a specification, manifest or `proctor.yaml` whose only problems are unknown keys still gets its other checks (INT-15, and MUT-01 and TBL-07 for the mutants and dimensions files) | No |
| `int15.set_checks_skipped` | While the manifest or a listed specification doesn't parse or can't be read, or a specification holds an unknown key, its finding comes first and the checks that need the whole set are skipped (INT-15) | No |
| `int16.protected_paths_hashed` | The authoritative report hashes each file only `protected_paths` protects (INT-16) | No |
| `int21.act_shows` | A repository driver that answers `shows` for a step that acts is refused (INT-21) | No |
| `int21.git_files` | INT-21 refuses a `.gitattributes` or `.gitignore` file in a repository driver's folder, which vendoring tools copy from third-party modules ([What Proctor refuses](../guides/repository-drivers.md#what-proctor-refuses)) | No |
| `int22.scripts_and_sims` | INT-22 and the lowest release `validate` names count the features the environment scripts and the `.sh` files they name use ([Requirements](../guides/install.md#requirements)) | No |
| `int22.visible_uses` | INT-22 finds the use of every feature on this page marked Yes or Partly | No |
| `int23.cli_needs_approval` | An authoritative run starts no cli command while the tested commit makes a protected change or changes a file a command names, unless `--approved-head` names the tested head (INT-23); the report's `trust.cli_commands`, `cli_files_changed` and `approved_head` | No: a check and a flag |
| `int25.owner_required` | An authoritative run, or its rehearsal, refuses a change that modifies, adds or removes a protected file no rule in the base's CODEOWNERS gives an owner, and lists each in `trust.unowned_protected_changes` (INT-25) | No |
| `int25.star_rule_depth` | INT-25, OD-16 and `proctor ci approval` read a CODEOWNERS rule whose last part is `*`, such as `/proctor/*`, as GitHub does, covering only the files directly in that folder, and `/*` only the files at the repository's root, and a word starting with `#` as the start of a comment (INT-25) | No |
| `invariants` | Environment invariants, `invariants` in `proctor.yaml` (INV-01) | Yes: `invariants` |
| `invariants.no_cleanup_keys` | An invariant with `retry` or `expect_one_of`, which are only for cleanup steps, is refused, so an alternative can't pass an invariant whose `expect` fails (INV-01) | No |
| `invariants.outside_application` | Invariants whose drivers read only a system outside the application add no app-log waits | No |
| `invariants.sample_once` | An invariant that failed is sampled once after each later scenario, without its wait, until it holds again | No |
| `kafka` | The kafka driver: `kafka.produce` writes a message to a topic, and `kafka.subscribe` and `kafka.messages` receive what is written to topics after the subscription opens, without a consumer group ([Kafka checks](drivers/brokers.md#kafka-checks)) | Yes: `official: kafka` |
| `kafka.group_offsets` | `kafka.group_offsets` reads a consumer group's committed offsets and lag on policy topics, and the policy's `read_groups` names the groups it may read; it shows the topics, so it checks a `kafka.produce` ([Consumer groups](drivers/brokers.md#consumer-groups)) | Yes: `kafka.group_offsets`, `read_groups` |
| `kafka.ready_groups` | The kafka policy's `ready_groups`: the ready check waits until each named consumer group is stable with members ([Consumer groups](drivers/brokers.md#consumer-groups)) | Yes: `ready_groups` |
| `kafka.subscribe_from` | A `kafka.subscribe` `from: { timestamp }` reads each partition from its first message at or after that time ([Kafka checks](drivers/brokers.md#kafka-checks)) | Yes: a `kafka.subscribe` `from` |
| `lambda` | The lambda driver: `lambda.invoke` and `lambda.url` invoke AWS Lambda handlers that run locally under the Runtime Interface Emulator ([lambda](drivers/aws.md#lambda)) | Yes: `official: lambda` |
| `lambda.not_a_sim` | Before the first scenario, the lambda driver sends `GET /__proctor/routes` to each function's endpoint, and an answer as a Proctor sim fails `proof not_a_sim` (SIM-02, [Lambda endpoints](drivers/aws.md#lambda-endpoints)); `proctor diff` lists a sim route that could answer a lambda step's invocation as `sim_route_answers_app` | No |
| `lambda.sim_target` | The lambda policy's `sim_target: true`, which lets a function's endpoint be a Proctor sim (SIM-02) | Yes: `sim_target` |
| `manifest.groups` | `group` on a manifest entry (ENV-04) | Yes: `group` |
| `manifest.place` | `place` on a manifest entry (ENV-04) | Yes: `place` |
| `manifest.split` | `split: scenarios` on a manifest entry, which shares the file's scenarios and tables out among instances one by one (ENV-04) | Yes: `split` |
| `matchers.absent_parent` | `absent` on a path below `$.body` fails as one that can't be judged when the field above the path is missing or isn't an object (or a list, for an index) ([Matchers](specifications.md#matchers)) | No |
| `matchers.absent_parent_facts` | `absent` on a path of two or more parts fails as one that can't be judged when the field above the path is missing or isn't an object (or a list, for an index), in every driver's fact ([Matchers](specifications.md#matchers)) | No |
| `matchers.app_data_marks` | Inside a value a driver's `fact_schema` declares as any value, by name or as a list's `items`, such as an http `body` or a ws message's `json`, the application's own `<x>_text` beside `<x>_truncated: true`, or `truncated: true`, is judged as data, not as a cut ([Cut text](specifications.md#cut-text)) | No |
| `matchers.at_least` | The `at_least` matcher, a lower bound on a JSON number | Yes: `at_least` |
| `matchers.at_most` | The `at_most` matcher, an upper bound on a JSON number | Yes: `at_most` |
| `matchers.contains_each_some` | `contains` takes `{ each: ... }` or `{ some: ... }` to judge every element, or one of them, that a filter on its path picks ([Matchers](specifications.md#matchers)) | Yes: `each` or `some` in `contains` |
| `matchers.contains_lists` | `contains` with a list of texts, each of which the text must contain | Yes: a list in `contains` |
| `matchers.cut_records` | A claim a part that was cut could change, on a record marked `truncated: true` or a list holding one, fails as one that can't be judged ([Cut text](specifications.md#cut-text)) | No |
| `matchers.differs` | The `differs` matcher | Yes: `differs` |
| `matchers.excludes` | The `excludes` matcher | Yes: `excludes` |
| `matchers.excludes_lists` | `excludes` on a list of texts, such as `$.attribute_keys`: no element may contain any of the texts | Partly: on a path the driver's fact schema types as a list; not on a free-form part, such as an http `body` |
| `matchers.excludes_values` | `excludes` on any value that can hold text, such as a whole JSON `$.body`: no text, key or number in it may contain any of the texts | Partly: on a path the driver's fact schema types as an object, a number or a list of other values than text; not on a free-form part, such as an http `body` |
| `matchers.length_bounds` | `length` with `at_least` and `at_most`, a range of list lengths | Yes: a mapping in `length` |
| `matchers.matches` | The `matches` matcher | Yes: `matches` |
| `matchers.matches_numbers` | `matches` on a JSON number, matched as the fact's JSON writes it | Partly: on a path the driver's fact schema types as a number, such as a cli step's `$.exit_code` and `$.duration_ms` or an http step's `$.status`; not on a free-form part, such as an http `body` or a cli `stdout_json` |
| `matchers.matches_references` | `${...}` in a `matches` pattern, inserted as literal text | Yes: a reference in a `matches` pattern |
| `matchers.overflow` | On a list a driver left elements out of (`overflow: true`), every claim but `any`, `present` and those on an element that is there fails | No |
| `matchers.truncated_text` | A claim on any text a driver marks as cut fails (HTTP-13) | No |
| `matchers.value_claims` | A value, not a mapping, as an `any` or `none` claim, which claims the element itself: `any: { $.permissions: groups }` | Yes: a value as a claim |
| `mcp` | The mcp driver: `mcp.connect`, `mcp.list_tools`, `mcp.list_resources`, `mcp.list_prompts`, `mcp.read_resource`, `mcp.call_tool` and `mcp.request` speak the Model Context Protocol to a server over Streamable HTTP ([mcp](drivers/apis.md#mcp)) | Yes: `official: mcp` |
| `mcp.headers` | The response headers in every mcp fact, `$.headers`, names in lower case, without `mcp-session-id` and with `set-cookie` redacted, and MCP-05, which refuses a header path with capital letters or naming `mcp-session-id` | Yes: a claim or save on an mcp step's `$.headers` |
| `mcp.sim_target` | The mcp policy's `sim_target: true`, which lets `base_url` be a Proctor sim (SIM-02) | Yes: `sim_target` |
| `mcp05.full_path` | MCP-05's message for a header path with capital letters gives the whole path to write instead, such as `$.headers.www-authenticate[0]` for `$.headers.WWW-Authenticate[0]` | No |
| `mode03.identity_required` | Authoritative mode needs the job's verified OIDC identity (MODE-03) | No |
| `mode06.cli_wrapper_required` | An authoritative run, or its rehearsal, refuses a cli driver without a binding `wrapper` (MODE-06) | No: a binding check |
| `mode06.host_paths` | An authoritative run, or its rehearsal, refuses a cli `wrapper` mount that holds `HOME`, holds or is inside Proctor's cache folder, or, with `--rw`, holds a folder on `PATH` (MODE-06) | No: a binding check |
| `mode06.private_tmpdir` | An authoritative run, or its rehearsal, refuses a Proctor `TMPDIR` or `--received` that overlaps, or a `--report` inside, a folder a cli `wrapper` mounts with `--ro` or `--rw`, two names for one folder counting as the same (MODE-06) | No: a binding check |
| `mode09.tool_path` | An authoritative run, or its rehearsal, runs `git`, `docker`, `ps` and a repository driver's command given by name only from `PATH` folders outside the checkout and the binding's program folders, gives the drivers and environment scripts that `PATH`, and refuses a tool found only there (MODE-09) | No |
| `mongodb` | The mongodb driver: `mongodb.find` and `mongodb.count` read the documents the application stored in MongoDB, as a user the driver proves can only read the declared collections (MONGO-05) ([MongoDB checks](drivers/databases.md#mongodb-checks)) | Yes: `official: mongodb` |
| `mutants.grouped_findings` | A MUT-01 finding several mutants share is one line with their count and ids | No: a message |
| `mutants.html` | The `proctor mutants html REPORT --out DIR` command, which draws a report of `proctor mutate` as HTML pages ([The HTML report](../guides/mutation-testing.md#the-html-report)) | No: a command |
| `mutants.id_form` | A mutant's id takes the form a scenario's id does, lower-case letters, `.` and `_` included (MUT-01) | Yes: a mutant id other than capital letters and digits, a hyphen and a number |
| `mutants.protected_paths` | A mutant may edit a file `protected_paths` lists outside `proctor/`; MUT-01 still refuses an edit under `proctor/`, `.github/`, CODEOWNERS and Git's attribute, submodule and LFS files ([Mutation testing](../guides/mutation-testing.md)) | Yes: a mutant that edits such a file |
| `mutants.validate_edits` | `validate` applies every mutant's edits (MUT-01) | No |
| `mutate` | Mutation testing, `mutation` in `proctor.yaml` and `proctor mutate` | Yes: `mutation` |
| `mutate.env_file` | `proctor mutate` gives `up` and `down` a `PROCTOR_ENV_FILE` read before the environment | No: what scripts do |
| `mutate.environment` | `proctor mutate` runs `environment`'s `prepare` once and its `up` and `down` from each copy, and reads the binding each `up` writes | Yes: `mutation` |
| `mutate.failures` | `proctor mutate`'s report and terminal give the first failing step and check of each scenario that failed (`failures`) | No: a report field |
| `mutate.first_error` | `proctor mutate` names, for a copy whose verdict is `error`, its first ERROR step, or the first scenario that didn't run, with its message, in the terminal and as `first_error` in the report | No: a report field |
| `mutate.instance_dir` | `proctor mutate` gives each copy a fresh instance folder | No |
| `mutate.instance_slot` | `proctor mutate` takes one instance number, as `run` does, and passes `PROCTOR_INSTANCE` to its scripts | No |
| `mutate.killed_by_only` | `proctor mutate --killed-by-only` runs each mutant with `killed_by` against only those scenarios | No: a flag |
| `mutate.killed_by_only_baseline` | With `proctor mutate --killed-by-only`, the baseline runs only the scenarios the selected mutants' `killed_by` name when each of them has `killed_by`, and the `Baseline:` line and `selected.baseline_scenarios` say so | No: a flag |
| `mutate.log_tail` | `proctor mutate` shows the last 20 lines of a failed `prepare`, `up` or `down` log under its line in the terminal, and as `log_tail` in the report, with secrets hidden as in a `run` | No: a report field |
| `mutate.logs` | `proctor mutate` writes each script's output to a log file and one progress line per copy | No |
| `mutate.selection` | `proctor mutate --mutants` picks mutants and `--only` the scenarios, tables, table cases or specifications they run against, as `run --only` takes them; both take commas and repeats | No: a flag |
| `mysql` | The mysql driver: `mysql.query` runs one parameterized, read-only query on MySQL or MariaDB, after the check that its user can only read the declared objects (DB-04, MYSQL-01, [MySQL checks](drivers/databases.md#mysql-checks)) | Yes: `official: mysql` |
| `od16.unowned_summary` | Without `protected_owners`, authoritative mode prints one `UNOWNED` line with the number of protected files (OD-16) | No |
| `otel` | The otel driver | Yes: `official: otel` |
| `otel.secret_scan` | Telemetry holding a credential or secret Proctor knows fails the step (`secret_in_telemetry`) | No |
| `otel.secret_scan_once` | A span or log record is searched for known credentials and secrets only in the first scenario or table case that reads it, so a later read that still returns it doesn't fail ([Telemetry](drivers/telemetry.md)) | No |
| `paths.bracket_names` | Quoted names in paths, `['…']` or `["…"]` (EXE-13) | Yes: a path in an expectation, claim or save that needs a quoted name |
| `paths.filter_conditions` | A filter's comparisons joined by `&&`, in a claim's or a `save`'s path, in a fake's `where` and in an HTTP sim route's `body_paths` ([Paths](specifications.md#paths)) | Yes: a filter with `&&` |
| `paths.filters` | A filter in a path, `[?@.id=='x']`, which picks the one element of a list whose value equals the given one, in an expectation, claim or `save` | Yes: a filter in a path |
| `paths.negative_indexes` | A negative index in a path, `[-1]` for the last element, in an expectation, claim or `save` | Yes: a negative index in a path |
| `policy_from` | `policy_from`, one driver taking another's policy (INT-18) | Yes: `policy_from` |
| `postgres.arrays` | A postgres array column, of any element type and any number of dimensions, reads as a JSON list, `NULL` elements as `null` ([PostgreSQL values](drivers/databases.md#postgresql-values)) | No |
| `postgres.timeout` | A postgres connection's `timeout`, the most a query call on it takes; the driver gives it, or its 5s default, as the limit for the call, so a longer step `timeout` is refused (TIME-13) | Yes: a connection's `timeout` |
| `progress.not_run_reason` | A NOT_RUN scenario's progress line names its reason in place of its time | No |
| `progress.revised_results` | A progress line is printed again when a late comparison changes a scenario's result | No |
| `progress.table_rows` | Progress lines name a table's row as `<table>/<case>` | No |
| `rabbitmq` | The rabbitmq driver | Yes: `official: rabbitmq` |
| `rabbitmq.deliver_trace_queue` | A firehose subscription to `amq.rabbitmq.trace` with routing key `deliver.<queue>` also reads `queue/<queue>`, so it checks a `rabbitmq.publish` to that queue on the same driver ([The default exchange and the firehose](drivers/brokers.md#the-default-exchange-and-the-firehose)) | No |
| `rabbitmq.permission_probes` | The rabbitmq driver's `scoped_permissions` proof (RABBITMQ-04) probes its user's configure, write and read permissions on names outside the policy and fails when RabbitMQ allows one, and the `monitoring_user` proof checks the management API's user ([The binding and permissions](drivers/brokers.md#the-binding-and-permissions)) | No |
| `rabbitmq.queue` | `rabbitmq.queue` reads a queue's depth and consumers through the management API, and the policy's `observe_queues` names the queues it may read ([Queue depth](drivers/brokers.md#queue-depth)) | Yes: `rabbitmq.queue`, `observe_queues` |
| `redaction.attribute_headers` | A key with dots is redacted when one of its parts is a redacted header name | No |
| `redaction.credential_headers` | A text or number under a key named `authorization`, `proxy-authorization`, `cookie` or `set-cookie`, in any case and at any depth, is hidden in assertions, saves, excerpts and the rest of the report and the terminal, as in transcripts | No |
| `redaction.everywhere` | A value at a redacted path is hidden wherever it appears in the run's output, numbers included | Partly: `redaction.json_paths`, `redaction.headers`; not the names Proctor always redacts, such as `password`, or an operation's `redact` list |
| `redaction.headers` | `redaction.headers` | Yes: `redaction.headers` |
| `redaction.hit_lists` | A name whose last word is `hits` or `places`, as in `proctor-spy`'s `secret_hits` and `secret_places`, isn't a sensitive name, so the secrets' names and places it lists show ([Security model](../security-model.md#what-proctor-enforces)) | No |
| `redaction.sensitive_field_names` | Only a field name made of letters, digits, `_` and `-` counts as a sensitive name, and one whose last word only describes the value, such as `token_type`, `secret_name` or `tokenSaid`, doesn't, so a file path used as a key, or a label beside a token, isn't hidden across the run ([Security model](../security-model.md#what-proctor-enforces)) | No |
| `redaction.sensitive_numbers` | A number at a path with a [sensitive name](../security-model.md#what-proctor-enforces) is hidden, as a text there is | No |
| `redaction.step_scoped` | A value only a sensitive name above it marks, such as at `$.components['cmd-hashpassword'].in[0]`, is hidden in its step's result but not in the rest of the run, unless it is a text under a name that holds `password`, `secret`, `token` or `api_key` as a whole word, at any depth, such as `$.password.hash.value` or `$.tokens[0].value`; a text of only letters shorter than 16 is hidden only in its step; and a field whose name only describes the value, such as `password.type` or `password.format`, isn't hidden for the name above it ([Security model](../security-model.md#what-proctor-enforces)) | No |
| `redaction.token_counts` | A name that counts tokens, whose last word is `tokens` after a word such as `max`, `input`, `output` or `total`, as in `max_tokens`, isn't a sensitive name, so its number shows ([Security model](../security-model.md#what-proctor-enforces)) | No |
| `redaction.wildcard` | `[*]`, for every element of a list, in `redaction.json_paths` and in an operation's `redact` and `scan` lists ([Operations](driver-protocol.md#operations)) | Partly: a `redaction.json_paths` entry with `[*]`; not an operation's `redact` or `scan` list, which the driver gives |
| `redis` | The redis driver | Yes: `official: redis` |
| `redis.pubsub` | The redis driver's Pub/Sub reads, `redis.subscribe` and `redis.messages`, and its policy's `channels` | Yes: `redis.subscribe`, `redis.messages`, policy `channels` |
| `references.escape` | `$${` writes a literal `${` wherever Proctor replaces references | Yes: `$${` in a step's `with` or expectations, or a driver policy |
| `references.fill_messages` | `${fill(N)}` in the message a step sends on kafka, rabbitmq, sqs, grpc and lambda: a `kafka.produce`'s key, value and header values, a `rabbitmq.publish`'s body and header values, an `sqs.send`'s body and attribute values, a `grpc.call`'s `message`, `messages` and `metadata` values, a `lambda.invoke`'s `event`, and a `lambda.url`'s `headers`, `body` and `body_text` ([References](specifications.md#references-and-tables)) | Yes: `${fill(N)}` in a step's `with` on one of those drivers |
| `references.hmac` | `${hmac.sha256(...)}` and `${hmac.sha512(...)}` sign a step's arguments with a declared secret ([Signatures](specifications.md#signatures)) | Yes: `${hmac...}` in a step's `with` |
| `references.secret_matchers` | `${secret.<name>}` in `excludes` and `differs` | Yes: `${secret...}` in a step's `excludes` or `differs` |
| `references.text_where_text` | A whole reference to a number or a boolean is sent as its text where the operation's `args_schema` takes only text | No: how Proctor fills in a value |
| `references.time` | `${time.now}` and `${time.today}`, with offsets and formats, read once per scenario, and the report's `time_now` ([Times](specifications.md#times)) | Yes: `${time...}` in a step's `with`, expectations or `retry` |
| `references.uuid` | `${uuid.<label>}`, a random version-4 UUID made once per scenario run and label, which counts as `${run.id}` does for FIX-05 and EXE-09 ([UUIDs](specifications.md#uuids)) | Yes: `${uuid...}` in a step's `with`, expectations or `retry`, or in `expect_logs` |
| `relations` | `relations`, state checks across drivers (INT-20) | Yes: `relations` |
| `relations.tables` | A cassandra, mysql, postgres or sqlite read reports `<connection>/<table>` for each declared table its query names, so a relation can name one table ([Database targets](drivers/databases.md#database-targets)) | No |
| `relations.wildcards` | Each `{}` in a relation's target matches any text within one segment, and a read whose target lies below a `shows` target counts (INT-20) | No |
| `rep11.images` | The binding's `images`, one digest pair per image (REP-11) | No: a binding key |
| `rep11.job_images` | A binding `images.<service>` entry with only `built_digest` for a service a compose job runs, which every such service needs in authoritative mode, and `run_by` in the report (REP-11) | No: a binding key |
| `rep11.programs` | The binding's `programs`, a program file's SHA-256 as what the run tests, read by Proctor and compared with the build's (REP-11) | No: a binding key |
| `rep13.aborted_field` | The report of an interrupted run has `aborted: true` | No |
| `rep13.sigterm` | SIGTERM stops a run as SIGINT does | No |
| `rep14.panic_internal` | A panic inside a scenario makes it ERROR `internal`, and the run goes on | No |
| `report.always` | A report is written on every exit, atomically | No |
| `report.assertion_at` | An assertion whose path holds a filter or negative index gives the path it resolved to in `at` | No |
| `report.assertion_differences` | A failed `equal`, `unordered` or `matches` says in `differences` where the value differs, and the terminal cuts a value longer than 200 bytes | No |
| `report.assertion_redacted` | An assertion's `redacted` says why each value it shows as `[redacted]` because of its path is hidden | No |
| `report.assertion_secrets` | An assertion that didn't pass names, in `secrets`, what its `expected` or `actual` holds that Proctor shows as `[redacted]` | No |
| `report.claim_differences` | A failed `any` names its closest element and the claim keys it differs at, and says in `differences` where its values differ | No |
| `report.cleanup_not_needed` | A scenario whose cleanup steps were each NOT_RUN `cleanup_not_needed` reports its cleanup as `NOT_NEEDED`, not `PASS` | No |
| `report.file_argument` | `proctor report show`, `report verdict` and `mutants html` take the report they read as their last argument ([Commands](cli.md#commands)) | No: a command's arguments |
| `report.first_failure` | A scenario's `first_failure` in the report | No |
| `report.handle_close_failed` | A handle whose close failed turns a passing scenario into ERROR, reason `handle_close_failed` ([Handles](driver-protocol.md#handles)) | No |
| `report.handle_close_gone` | A handle that couldn't be closed because its driver had stopped (`gone`) turns a passing scenario into ERROR `handle_close_failed`, as a `failed` close does, and the message names each such handle ([Handles](driver-protocol.md#handles)) | No |
| `report.instance_problem_once` | A scenario NOT_RUN `instance_not_started` refers to its instance's `problem`, given once, instead of repeating it | No |
| `report.local_commit` | A local report's `provenance.commit` and `provenance.worktree_dirty`: the commit checked out when the run started, and whether the working tree had changes then | No |
| `report.local_label` | Every local `RESULT:` line ends `(exit <n>, local, non-authoritative)` | No |
| `report.not_run_once` | A run whose every scenario is NOT_RUN for one reason prints one line for them, not one per scenario and step, and names the reason on its `RESULT` line | No |
| `report.passes_with_help` | `summary.passes_with_help` and the line under `RESULT` list the passes that needed help: an `eventually` past its first sample, or a `consistently` or `never` passed on samples (TIME-05) ([Passes that needed help](reports.md#passes-that-needed-help)) | No |
| `report.proof_names` | The official drivers name each proof with an identifier, such as `read_only` or `scoped_permissions`, the same for every connection, with the connection and the rule in its `detail`, so `report verdict --proof` can require it ([Messages](driver-protocol.md#messages)) | No |
| `report.repository_image` | A repository driver's `image` is in the report's `drivers[]` whenever `proctor.yaml` gives it, also when the driver ran on this machine ([Reports](reports.md)) | No |
| `report.scenario_duration` | A scenario's `duration_ms` in the report | No |
| `report.show` | The `proctor report show` command | No: a command |
| `report.show_pacing` | A step's line, in a run's terminal output and in `proctor report show`, gives the time its `wait` paused and how many repetitions were sent | No |
| `report.shutdown_problems` | A driver that didn't answer `shutdown`, didn't exit within 2 s of it or exited with an error is named in a `WARNING` line in the terminal and in `drivers[].shutdown_problems`, without changing the result ([Writing a driver](../guides/repository-drivers.md#writing-a-driver)) | No |
| `report.status_response` | When an `equal` on `$.status` fails, the report shows the response's `error` and `message` | No |
| `report.summary_fields` | The summary's `plain_scenarios`, `table_cases`, `steps`, `failed_ids` and `errored_ids` | No |
| `report.verdict` | The `proctor report verdict` command: a pipeline's final gate on a saved report ([The verdict](../guides/ci-github.md#the-verdict)) | No: a command |
| `report.verdict_all_proofs` | `proctor report verdict` rejects a report with a driver proof that isn't `proven` unless `--allow-unproven` names it, and `--proof` only requires that a driver reports a proof ([The verdict](../guides/ci-github.md#the-verdict)) | No |
| `report.verdict_cancelled` | `proctor report verdict --needs` says a run was cancelled, in one line, without reading the report, when every job that didn't succeed was `cancelled`, and exits 1, not 3 ([The verdict](../guides/ci-github.md#the-verdict)) | No |
| `report.verdict_driver_proof` | `proctor report verdict --proof DRIVER/NAME` and `--allow-unproven DRIVER/NAME` look only at the proofs of the driver `proctor.yaml` names `DRIVER` ([The verdict](../guides/ci-github.md#the-verdict)) | No |
| `report.verdict_report_shape` | `proctor report verdict` rejects a report without a `summary` whose `scenarios` count is the number of different scenarios it lists, a placed file's counted once, one without `summary.integrity_violations`, one whose `drivers`, a proof, `proofs` or `summary.integrity_violations` has the wrong type, one with a scenario entry that has no `id` or `specification`, names an instance the report doesn't list, or repeats another for the same instance, and an authoritative report without a `drivers` list or whose tested commit, base, run or attempt is missing ([The verdict](../guides/ci-github.md#the-verdict)) | No |
| `report.verdict_unowned_changes` | `proctor report verdict` rejects an authoritative report whose `trust.unowned_protected_changes` is missing or lists a file (INT-25, [The verdict](../guides/ci-github.md#the-verdict)) | No |
| `requires` | `requires` in `proctor.yaml` (INT-22) | No: a Proctor without it refuses the key |
| `requires.minimum` | `requires.proctor` may name a release, `"X.Y.Z"`: its series from that release on, so an earlier release of the series refuses the specifications; validation refuses a `requires.proctor` that names an earlier release than a used feature's, and `validate` and `proctor init` suggest the lowest release with every feature used; on a development build, for a feature in no release yet, the release it is labelled for when the build runs that release's specifications, or else the next series (INT-22, [Requirements](../guides/install.md#requirements)) | Yes: `requires.proctor` with a patch version |
| `requires.series` | `requires.proctor` names a release series, `"X.Y"`; a build of another series refuses the specifications, naming the command that installs that series and the release notes in between, and a development build counts as the next release of its release's series and of the next (INT-22, [Requirements](../guides/install.md#requirements)) | No: a Proctor without it refuses a series as malformed |
| `run.base_environment` | `proctor run --authoritative`: Proctor starts the environment with the base commit's scripts, copied outside the checkout, given Docker's `DOCKER_HOST`, `DOCKER_CONTEXT`, `DOCKER_CONFIG`, `DOCKER_CERT_PATH`, `DOCKER_TLS_VERIFY` and `XDG_RUNTIME_DIR` when set, and `--environment-var` ([The environment from the base commit](../guides/ci-github.md#the-environment-from-the-base-commit)) | No |
| `run.base_environment_approved_head` | In an authoritative run, an `--approved-head` naming the head the run tests takes the environment from the tested commit instead of the base, and the report's `trust.environment` is `approved_head`; an `--approved-head` naming another commit is refused without a cli driver too (INT-23, [When the base's environment is broken](../guides/ci-github.md#when-the-bases-environment-is-broken)) | No |
| `run.base_environment_instances` | `proctor run --authoritative --instances N` starts N instances with the base commit's scripts, up to its `instances.max`, checks each one's binding and refuses bindings that name different builds (ENV-02), and gives each one's SHA-256 in `instances.runs[].binding_sha256` ([The environment from the base commit](../guides/ci-github.md#the-environment-from-the-base-commit)) | No: a flag |
| `run.base_environment_modes` | In an authoritative run, the copy's `base-<random>` folder is `0700` and the folders inside it `0755`, whatever the umask, so a container can read a bind-mounted folder of the copy as another user, or as root with every capability dropped ([The environment from the base commit](../guides/ci-github.md#the-environment-from-the-base-commit)) | No |
| `run.brief` | `proctor run --brief`: one line per scenario that didn't pass, with its first failing or erroring step and assertion, then the `RESULT` line ([Brief output](cli.md#brief-run-output)) | No: a flag |
| `run.brief_differences` | A `run --brief` failure line ends with the first place where the value differs, such as where a pattern stops matching, and cuts what comes before it first ([Brief run output](cli.md#brief-run-output)) | No |
| `run.browser_screenshots` | `proctor run --browser-screenshots <folder>` saves a PNG of the page when a browser step fails or errors and names it in the step's `evidence.screenshot`; local runs only (MODE-08, [Browser screenshots](drivers/browser.md#browser-screenshots)) | No: a flag |
| `run.findings_one_pass` | An authoritative run, or a rehearsal, that an integrity finding stops still reports the findings that need no driver started, such as SIM-01 beside INT-14, the binding's and the official drivers' checksums (INT-17) | No |
| `run.github_event` | `proctor run --authoritative --github-event`: the pull request head or base from the GitHub Actions job's event, with its name checked against the OIDC token's `event_name` ([The GitHub event](../guides/ci-github.md#the-github-event)) | No: a flag |
| `run.id_fixed_width` | A placed scenario's and a fixture's `${run.id}` hold the instance's number in two digits on any number of instances, one included, so their length doesn't change with the instance count ([The run id](specifications.md#the-run-id)) | No: the form of a value Proctor makes |
| `run.id_placed_instance` | A placed scenario's `${run.id}` holds the instance's number, so it differs on each instance | No: the form of a value Proctor makes |
| `run.id_placed_letters` | A placed scenario's `${run.id}` adds `i` and the instance's number, so the run id keeps to lower-case letters, digits and `-` on any number of instances | No: the form of a value Proctor makes |
| `run.instances` | Parallel instances: `environment.instances` and `proctor run --instances` | Yes: `instances` |
| `run.instances_driver_list` | On several instances, the terminal lists drivers the same on every instance once, marked `(all instances)`, before each instance's own drivers ([Parallel instances](../guides/parallel-instances.md#run)) | No |
| `run.instances_queue` | The instances of a run take files from one shared queue, largest first by step count, instead of a plan made before the run from saved durations ([Parallel instances](../guides/parallel-instances.md#run)) | No |
| `run.json_refusals` | A `run` refused before it reads the configuration reports on stdout with `--json` | No |
| `run.only` | `proctor run --only` | No: a flag |
| `run.plan_fewer_reason` | When a run starts fewer instances than `--instances` asks for, it says why on stderr | No |
| `run.proof_once` | A failed driver proof is printed once, as its `INTEGRITY` line, not also under its driver in the `Drivers:` list ([Results and reasons](reports.md#results-and-reasons)) | No |
| `run.recover_down` | A run first runs `down` for an instance number whose last run never finished its own | No |
| `run.rehearse` | `proctor run --authoritative --rehearse`: every authoritative check but the GitHub-only ones, reported as `mode: rehearsal` | No: a flag |
| `run.report_path_checked` | `proctor run` checks the `--report` path before anything starts | No |
| `run.rerun_failed` | `proctor run --rerun-failed` | No: a flag |
| `run.reuse_instance` | `proctor run --reuse-instance N` runs against an instance that `proctor env up` left up | No: a flag |
| `run.script_log_tail` | A failed `prepare`, `up` or `down` shows its log's last lines, scrubbed, in the terminal and as `log_tail` in the report; a failed `prepare` is reported once, not per instance | No |
| `run.stop_leftovers` | After `down`, Proctor stops what is still in the scripts' process group (`left_running`) | No |
| `sandbox` | `proctor-sandbox`, shipped with `proctor`, runs a program in a Docker container without network, with a read-only root and only the folders and variables it is given, and removes the container even when it is killed; as the cli binding's `wrapper`, the cli driver checks its options (CLI-02) and reports `proof sandbox: proven` ([proctor-sandbox](drivers/programs.md#proctor-sandbox)) | No: a program |
| `sandbox.socket_folders` | `proctor-sandbox` refuses a `--ro` or `--rw` folder that holds a place where this user's Docker clients find a socket, rootless Docker's and Docker Desktop's included, or is named as Docker's socket or a folder that holds one, by the rule the cli `container` proof uses, which also counts `/run/user` and any path in it ([proctor-sandbox](drivers/programs.md#proctor-sandbox)) | No |
| `sandbox.tmpdir_first_rw` | `proctor-sandbox` gives the program the first `--rw` folder as `TMPDIR`, or `/tmp` without one, so Proctor's own `TMPDIR` can stay outside every mounted folder | No |
| `save.capture` | `save` with `from` and `capture` | Yes: `capture` |
| `save.secret` | `save` with `secret: true` | Yes: `secret: true` |
| `save.secret_on_failure` | A `secret: true` save is hidden also when its step fails, times out, runs out its window or is interrupted | Yes: `secret: true` |
| `sim.ai_compaction` | An `anthropic` answer's `compaction` block and stop reason, sent whole for compaction on demand and as a `compaction_delta` for compaction at a threshold, as the request asks ([Faking an AI model](drivers/fakes.md#faking-an-ai-model)) | No |
| `sim.ai_stream_faults` | An `anthropic` or `openai` answer of `proctor-sim http` takes `stream`, which pauses between events, stops the stream after a number of events, sends an error event or drops the connection ([Faking an AI model](drivers/fakes.md#faking-an-ai-model)) | Partly: `stream` in an `anthropic` or `openai` answer of a `respond` step; a route file's use works but isn't seen |
| `sim.ai_thinking` | An `anthropic` answer's `thinking` blocks, with their signature, and `redacted_thinking` blocks, in JSON and streamed ([Faking an AI model](drivers/fakes.md#faking-an-ai-model)) | No |
| `sim.ai_tool_input_text` | A tool's `input` in an `anthropic` answer, or `arguments` in an `openai` one, may be text, sent as it is, such as JSON cut short ([Faking an AI model](drivers/fakes.md#faking-an-ai-model)) | Partly: a tool's `input` or `arguments` given as text in a `respond` step's answer; a route file's use works but isn't seen |
| `sim.modes` | One program, `proctor-sim MODE`, is the sim of every mode (`http`, `ws`, `grpc`, `oidc`, `mail`, `ses` and `otel`), with `--file` for its settings file, and answers `GET /__proctor/routes` as `sim: proctor-sim` with its `mode` and `GET /__proctor/received` ([The sim program](drivers/fakes.md#the-sim-program)) | Partly: a fake of a sim mode, or an `environment` script, or a `.sh` file under `proctor/` one names, whose text names `proctor-sim` ([Requirements](../guides/install.md#requirements)) |
| `sim01.authoritative_file_required` | An authoritative run, or a rehearsal, refuses a fake of mode `http`, `ws`, `grpc`, `oidc` or `mail` without policy `file`, before any driver starts (exit 4, SIM-01; [The file a sim serves](drivers/fakes.md#the-file-a-sim-serves)) | No |
| `sims.cache` | `proctor sims download --platform linux/ARCH` without a folder prints the folder of that platform's `proctor-sim` and `proctor-spy`, checked against the SHA-256 `proctor` holds: beside `proctor`, or one in the user's cache folder it downloads into once and checks on every call; `scripts/build.sh` cross-builds them beside `proctor` ([Simulators in containers](drivers/fakes.md#simulators-in-containers)) | No: a command |
| `sims.download` | `proctor sims download --platform linux/ARCH DIR` writes the running build's simulators and `proctor-spy` for that platform into `DIR`, from beside `proctor` or downloaded, checked against the SHA-256 the build gave `proctor` ([Simulators in containers](drivers/fakes.md#simulators-in-containers)) | No: a command |
| `spy` | `proctor-spy`, shipped with `proctor`, records the arguments, environment variable names and secrets that reach a program the application starts, then runs it ([Programs the application starts](drivers/fakes.md#programs-the-application-starts)) | Partly: an `environment` script, or a `.sh` file under `proctor/` one names, whose text names `proctor-spy` ([Requirements](../guides/install.md#requirements)) |
| `spy.jsonl` | `proctor-spy` appends one JSON line per run, `kind: exec`, to the file `PROCTOR_SPY_FILE` names, under a lock, and a fake of mode `spy` reads it ([Programs the application starts](drivers/fakes.md#programs-the-application-starts)) | Partly: a fake of mode `spy`, or a script as for `sim.modes` whose text names `PROCTOR_SPY_FILE` |
| `spy.secret_places_list` | `proctor-spy`'s record gives `secret_places` as a list of `{ name, place }` ([Programs the application starts](drivers/fakes.md#programs-the-application-starts)) | No: a program |
| `sqlite` | The sqlite driver: `sqlite.query` reads an SQLite database file read-only, through SQLite's authorizer ([SQLite checks](drivers/databases.md#sqlite-checks)) | Yes: `official: sqlite` |
| `sqlite.ctes` | A sqlite query may read its own common table expressions, `WITH RECURSIVE` included (SQLITE-03) | No |
| `sqs.peek_hold` | The sqs policy's `peek_hold` (SQS-03) | Yes: `peek_hold` |
| `sqs.peek_overflow` | `sqs.peek` reports a read that left messages out as `overflow` with `overflow_reason`, so claims on `$.messages` and `$.count` but `any` and `present` fail ([AWS](drivers/aws.md)) | Partly: a claim or save on an sqs step's `$.overflow` or `$.overflow_reason` |
| `sqs.peek_redrive_refused` | `sqs.peek` refuses a queue that has a redrive policy (SQS-04) | No |
| `step.repeat` | `repeat` on a step or a table of one step, which sends it several times, and `${repeat.index}` (EXE-17, TIME-15, [Pacing and repeating a step](../guides/specifications.md#pacing-and-repeating-a-step)) | Yes: `repeat` |
| `step.timeout` | `timeout` on a step or an invariant | Yes: `timeout` |
| `step.wait` | `wait` on a step or a table of one step, a pause before it is sent (TIME-15, [Pacing and repeating a step](../guides/specifications.md#pacing-and-repeating-a-step)) | Yes: `wait` |
| `steps.after_skipped_act_any_result` | A step that runs after an earlier failure skipped one of the scenario's acts is marked `after_skipped_act` whatever its result, so a pass that may come from the skipped act shows it ([Reports](reports.md)) | No |
| `table.time` | `eventually`, `consistently` or `never` on a table | Yes: on a table |
| `tables.cleanup_row` | A table's cleanup can use `${row.<column>}` and the values its row saved | Yes: `${row...}` in a table's cleanup |
| `tables.covers` | Table coverage, `covers` and `dimensions` (TBL-07) | Yes: `covers`, `dimensions` |
| `tables.covers_modes` | A coverage set's `mode`: `each_combination`, `pairwise` or `each_value` (TBL-07) | Yes: `mode` on a set in the dimensions file |
| `tables.row_reason` | A table row whose own steps passed but which the table-wide `app_logs` check failed says so: `rows[].reason` in the report and "(steps passed; table-wide app_logs)" in the terminal ([Reports](reports.md)) | No |
| `tables.run_id_first_case` | A table's rows share one `${run.id}`, made from its first row's id | No: the form of a value Proctor makes |
| `tables.steps` | A table's `steps`: each row runs several steps as its own scenario | Yes: `steps` on a table |
| `tables.teardown` | A table's `teardown`, run once after its last row | Yes: `teardown` on a table |
| `tbl09.cleanup_undoes_setup` | Validation refuses a table's cleanup that undoes its setup after every row (TBL-09) | No |
| `time05.notice` | A passing `consistently` or `never` step has a `notice` (TIME-05) | No |
| `time08.due_schedule` | Samples are due on a fixed schedule, and due samples a slow sample overran are counted (TIME-08) | No |
| `time14.accumulates` | `eventually` with only absence claims on a read of what has arrived so far is refused (TIME-14) | No |
| `time14.time_bounds` | A lower bound on a time, a fact whose name ends in `_ms` such as `duration_ms` or `settled_ms`, doesn't count as waiting for something to arrive (TIME-14) | No |
| `totp` | The totp driver: `totp.code` computes time-based one-time codes from a secret seed or an `otpauth://totp/` URI ([totp](drivers/totp.md)) | Yes: `official: totp` |
| `totp.used_until_per_secret` | The totp binding's `used_until` maps a name to a Unix time and holds back only the codes of the shared secret that `<name>_env` gives, not those of a secret a step saved during the run, such as an enrolment's `otpauth://` URI ([totp](drivers/totp.md)) | No: a binding key |
| `transcripts` | Approved transcripts, `transcript: true` and `transcripts` in `proctor.yaml` | Yes: `transcript: true`, `transcripts` |
| `update_check.cache` | The update check asks GitHub at most once a day, keeping its answer in `proctor/update-check.json` in the user's cache folder ([Update](../guides/install.md#update)) | No |
| `update_check.series` | When the newer release is of a later series than the `requires.proctor` of the `proctor.yaml` the command read, the update notice names the release notes whose breaking changes the specifications need, instead of a plain update ([Update](../guides/install.md#update)) | No |
| `validate.integrity` | `validate`, a local `run` and `mutate` run on the working tree, as it is on disk, the static checks on protected inputs: symbolic links, submodules, nested repositories and Git LFS where protected inputs live (INT-13), more than one CODEOWNERS file (INT-11) and diff-hiding Git attributes (INT-14); `validate --commit` runs them on the commit and gives its ID as `report.commit` | No |
| `validate.no_git` | `proctor validate` outside a Git repository | No |
| `validate.reuse_instance` | `proctor validate --reuse-instance N`, which starts the drivers with the binding, `PROCTOR_ENV_FILE` and `${instance.*}` values of instance N that `proctor env up` left up, without contacting the application | No: a flag |
| `version.feature_releases` | `proctor version --features` prints each feature with the release that brought it, and `--json` gives `features` as an object from name to release | No |
| `version.protocol` | `proctor version --json` gives `protocol`, the driver protocol version this build speaks ([Protocol versions](driver-protocol.md#versions)) | No |
| `waive.reason_length` | Validation refuses a waiver whose reason is shorter than 10 characters, under the waived rule ([Validation](specifications.md#validation)) | No |
| `waive.rows` | A table waiver that names its rows | Yes: `rows` |
| `waive.state_check` | `waive: { EXE-07: <reason> }` waives a step's state check ([Validation](specifications.md#validation)) | Yes: `waive: { EXE-07: … }` |
| `ws.ca_bundle` | `ca_bundle` in the ws binding: a `wss` or `https` `base_url` trusts only the CA certificates of that PEM file ([ws](drivers/apis.md#ws)) | No: the binding |
| `ws.sim_target` | The ws policy's `sim_target: true`, which lets `base_url` be a Proctor sim (SIM-02) | Yes: `sim_target` |
