# proctor diff reference

`proctor diff` compares the protected files of two versions and lists every change, weakenings first. It reads two commits (`--base` and `--head`, or a test merge and `--pr-head`; see [commands](cli.md)), or two folders.

## Comparing two folders

`proctor diff --base-dir DIR --head-dir DIR` compares two folders instead of two commits, without Git: each folder stands for the repository's root, and `-c` names the configuration inside both (default `proctor/proctor.yaml`). The result, `--change-kind` included, is the one two commits holding the same files would give, with the folders' paths for `base` and `head`.

- Every file under each folder is compared, ignored ones included, except `.git`; a file's executable bit and a symbolic link's target count as Git records them. A folder holding anything else, such as a socket, stops the comparison (exit 4, INT-08).
- Give both flags, and none of `--base`, `--head` and `--pr-head`; a folder that isn't there is refused (exit 3).
- Nothing relates the two folders, so INT-09's merge-base check doesn't apply.

## proctor diff kinds

Each kind is a weakening unless its row says otherwise. Where a row links a page, that page describes the kind.

| Kind | Weakening |
|---|---|
| `scenario_removed`, `table_row_removed`, `step_removed`, `setup_step_removed` | removed, with the number of `assertions_lost` (a setup step that became cleanup counts as removed) |
| `assertion_removed`, `assertion_weakened` | an assertion was removed that no `equal` on its value, or on a value holding it, still checks, or one loosened (see [Matchers](specifications.md#matchers)); in a setup step, both are listed with the other changes |
| `step_moved_to_setup` | a verification step became setup |
| `invariant_removed`, `invariant_changed` | an environment invariant was removed, or its request, timing or expectations changed; an added one is listed with the other changes |
| `cleanup_step_removed`, `step_moved_to_cleanup`, `cleanup_made_conditional`, `cleanup_condition_changed` | a cleanup step was removed; a verification step became cleanup; a cleanup step gained `unless_passed`, or names another step there (see [Cleanup](../guides/specifications.md#cleanup)) |
| `cleanup_outcome_added` | an `expect_one_of` cleanup step accepts an outcome it didn't, so fewer leftovers turn a pass into ERROR; a changed `retry` is listed with the other changes |
| `driver_changed`, `driver_origin_changed` | a step's `do` names another driver; a driver's `official` or `program` changed, or it switched between them |
| `driver_program_changed` | a repository driver's `sha256` pin was added or changed, so its steps run another program |
| `operation_now_observes` | a repository driver's operation went from `act` to `observe` |
| `driver_policy_changed` | a driver's policy or `policy_from` changed in a way no other kind names (see [SQS peeks](drivers.md#sqs-peeks)) |
| `destructive_removed`, `read_declared`, `state_check_declared`, `max_body_bytes_higher` | an http policy lost a `destructive` entry, gained a `reads` entry or a path it `shows`, or raised `max_body_bytes` (see [http](drivers.md#http)); a new `relations` entry is also `state_check_declared` (see [State checks across drivers](specifications.md#state-checks-across-drivers)) |
| `docker_scope_widened`, `docker_scope_narrowed` | the docker driver's `scope` gained or lost a label (see [Docker checks](drivers.md#docker-checks)) |
| `variant_accepted`, `variant_removed` | a variant added to `accepted_variants`; a step no longer uses its variant |
| `state_check_waived`, `state_check_waiver_changed`, `rule_waived` | `no_state_check` or a `waive` added to a step, or arriving with an added scenario, or with an added row of a table that has one, or a `no_state_check` reason changed (see [Validation](specifications.md#validation)) |
| `time_check_changed`, `wait_longer`, `window_shorter`, `sampling_sparser` | a time check was added, removed or changed kind, waits longer, watches for less time or samples less often; a removed `eventually` is listed with the other changes |
| `step_timeout_longer` | a step's `timeout` was added, raised or removed (see [Step timeouts](../guides/specifications.md#step-timeouts)) |
| `max_window_longer`, `max_samples_higher`, `min_interval_shorter`, `max_call_longer` | a `time_limits` value loosened |
| `redaction_removed` | a `redaction.json_paths` or `redaction.headers` entry removed; one written another way (`$['a'].b` for `$.a.b`, or a header in other letter case) still counts |
| `identity_check_removed`, `identity_check_changed` | the identity check was removed, or its driver, path or `user_id` changed |
| `app_logs_removed`, `app_log_level_removed`, `app_log_field_changed`, `app_log_unparsed_allowed`, `app_log_flush_shorter` | the app-log check loosened; `app_log_flush_shorter` when `flush_wait` became shorter for a file or an `otel` source, an unset value counting as that source's default |
| `log_error_allowed`, `log_count_removed`, `log_count_raised` | `expect_logs` allows more; a scenario that became a table row with the same id, or a row that became a scenario, is compared with the table's |
| `transcript_dropped`, `approved_log_dropped`, `scrub_widened`, `log_order_relaxed` | a scenario or table no longer compares its transcript or log with the approved one, or the comparison hides or reorders more (see [Approved transcripts and logs](../guides/approvals.md)); an edited approved file is listed with the other changes |
| `coverage_dropped`, `dimension_value_removed`, `coverage_exception_added` | a table's `covers`, a set, a set's column or the `dimensions` key was removed, a dimension lost a value, or a set gained an exception (see [Tables](../guides/specifications.md#tables)) |
| `mutant_removed`, `mutant_changed`, `mutation_changed`, `mutation_removed` | a mutant was removed or plants another defect, or the `mutation` key changed or was removed (see [Mutation testing](../guides/mutation-testing.md)) |
| `parallel_safe_enabled` | `environment.parallel_safe` became true, so a run may split the files among instances |
| `group_left`, `place_changed` | a manifest entry, matched by its id or else by its path, left its `group`, or its `place` changed or was removed, so it may run on another instance, or no longer first or last on each; an entry whose id and path both changed matches none, so only the changed manifest is listed; joining a group and gaining a place are listed with the other changes (see [Parallel instances](../guides/parallel-instances.md)) |
| `not_analysed` | the configuration, the mutants file, the dimensions file, a `time_limits` value or a scenario changed but doesn't decode on one side, so read the file diff; a specification file that doesn't parse is listed under `unparsed` instead, its scenarios as removed or added |
| `driver_added`, `driver_pin_removed`, `operations_changed`, `destructive_declared`, `identity_check_added` | not weakenings: listed with the driver changes (`driver_changes` with `--json`), for an added driver, a removed `sha256` pin, an added, removed or `observe`-to-`act` operation, an added `destructive` entry, and an added identity check |

Every added scenario, table row and step is listed under `Added steps`, one line each with its act and every expectation (`added_steps` with `--json`, and in the authoritative job summary), since a new expectation that guesses wrong is as easy to miss as a removed one. An assertion that moved to another step sending the same request is listed under `Moved assertions (not lost)` as `assertion_moved` (`assertion_moves` with `--json`), not as a weakening. A scenario whose place among the others changed is listed as `reordered`, not as a weakening.
