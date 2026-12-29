# Sample: Proctor end to end

A users API, with its tests and comments removed, and a `proctor/` folder that checks it. The API stores users in PostgreSQL, publishes an event to Kafka on every write, exports traces, metrics and logs over OTLP/HTTP, asks an avatar service for each user it reads, and requires a bearer token from its demo `POST /login`.

`GET /api/v1/users/{id}` asks the avatar service, at `AVATARS_URL`, for `GET /v1/avatars/{id}`, and answers the user with its `avatar_url`. When that service can't be reached, takes longer than 2 seconds, or answers anything but 200 with a JSON `url`, the user is still answered 200, without `avatar_url`, and the app logs the WARN line `avatar unavailable`.

| Path | Contents |
|---|---|
| `compose.yaml` | The app, PostgreSQL, a single-node Kafka, `proctor-sim otel` and `proctor-sim http` as the avatar service, on `127.0.0.1` ports 18480, 15480, 19480, 14318 and 16480, each 10 higher for each instance number after 1 |
| `db/proctor-reader.sql` | The read-only role the `postgres` driver checks with |
| `proctor/proctor.yaml` | The official drivers (`http`, `postgres`, `otel`, `kafka`, and `fake` for the avatar service), identities, relations, an environment invariant that no stored name is empty, longer than 100 characters or holds a control character, the app-log check, transcript scrubbing and mutation |
| `proctor/specs/` | Create, read, update, delete and list, the 400, 404, 422 and 401 answers, each write checked in the database and on Kafka, and one request's spans and log line; `validation.yaml` holds three tables: names at the limits the API accepts (1 character, exactly 100 ASCII or multi-byte characters) read back exactly, names it refuses (empty, `null`, 101 characters, control characters) answered 422 with the rule they broke and nothing stored, and the list's page size for each `limit` (default 20, clamped to 100); `discovery-upstream.yaml` checks that a read user's `avatar_url` comes from the avatar service, and is left out when the service answers one that isn't an absolute http or https URL, and `discovery-state.yaml` holds a user renamed twice and the template of the campaign's sequences |
| `proctor/environments/sims/avatars.yaml` | The route file the avatar service's simulator answers from |
| `proctor/discovery.yaml` | The discovery campaign `proctor discover` runs: generated names for `USR-T01`, checkpoints, two implications, a sequence of user operations and three faults of the avatar service ([Discovery](#discovery)) |
| `proctor/approved/` | The approved transcript of USR-005 |
| `compose.reference.yaml` | What `up.sh` adds when `APP_IMAGE` is set: the app runs that local image, never pulled or built, instead of one built from this folder |
| `proctor/env/` | The environment scripts: `up.sh` builds and starts the stack as Compose project `proctor-sample` (`proctor-sample-<n>` for instance `n` after 1), logs in and writes the binding, and `down.sh` stops it and deletes its volumes. With `APP_IMAGE` set, `up.sh` starts that local image as the app instead of building one, such as a build of another commit that `proctor discover` compares with ([Comparing with a reference](../../docs/guides/discovery.md#comparing-with-a-reference)) |
| `proctor/mutants.yaml` | Three mutants, which `proctor mutate` builds and starts with the same scripts |

The login (`admin`, `sample-demo-password`), the JWT signing value and the trust authentication in `compose.yaml` are local demo values; never reuse them.

## Walkthrough

You need Git, Go 1.27.5 or later, Docker with Compose 2.18 or later, which `compose.reference.yaml`'s `!reset` needs, and curl. Nothing else may use the stack's ports while it runs. Run every command from the root of Proctor's checkout.

1. Build Proctor and its drivers:

   ```sh
   scripts/build.sh /tmp/proctor-bin
   export PATH="/tmp/proctor-bin:$PATH" PROCTOR_NO_UPDATE_CHECK=1
   ```

2. Validate the specifications and run them:

   ```sh
   proctor validate -c examples/sample/proctor/proctor.yaml
   proctor run -c examples/sample/proctor/proctor.yaml
   ```

   `validate` ends with `RESULT: PASSED (exit 0, local, non-authoritative)`. `run` runs `proctor/env/up.sh`, which builds and starts the stack, takes a token from the demo login and writes it, with the read-only database role's DSN, to the file Proctor names in `PROCTOR_ENV_FILE`, and writes the binding. A computer with the cores and the memory for it starts the stack twice and shares the files between the two; `--instances 1` starts it once ([How many instances](../../docs/guides/parallel-instances.md#how-many-instances)). The run lists the five official drivers with their checksums, proves that the database role can only read `users` (DB-04), passes all nine scenarios and every row of the three tables, 26 in all, runs `proctor/env/down.sh`, which stops the stack, and ends with `RESULT: PASSED (exit 0, local, non-authoritative)`. To keep the stack up between runs while you look around, use `proctor env up -c examples/sample/proctor/proctor.yaml`, `proctor run -c examples/sample/proctor/proctor.yaml --reuse-instance 1` and `proctor env down -c examples/sample/proctor/proctor.yaml` ([Keep an environment up](../../docs/guides/environments.md#keep-an-environment-up)).

3. Break agreed behavior. In `examples/sample/internal/adapters/repositories/postgres/repository.go`, change `"UPDATE %v SET name = $1 WHERE id = $2"` to `"UPDATE %v SET nickname = $1 WHERE id = $2"` and run again; `up.sh` rebuilds the app:

   ```sh
   proctor run -c examples/sample/proctor/proctor.yaml
   ```

   USR-002, "A user's name can be changed", fails and the run exits 1 with `RESULT: FAILED (exit 1, local, non-authoritative)`. The rename answers 500 instead of 200, the read and the database still hold the old name, no `user.updated` event reaches Kafka, and the app-log check reports the unexpected ERROR line `update user failed` with PostgreSQL's error. Undo the change:

   ```sh
   git checkout examples/sample/internal/adapters/repositories/postgres/repository.go
   ```

4. Run the mutants:

   ```sh
   proctor mutate -c examples/sample/proctor/proctor.yaml
   ```

   For the unchanged copy and each mutant in `proctor/mutants.yaml`, `up.sh` builds and starts the stack from a copy of the checkout and `down.sh` stops it. The baseline passes, the three mutants are `killed`, and the command ends with `RESULT: PASSED (exit 0, local, non-authoritative)` after a few minutes. It leaves the stack stopped.

## Discovery

```sh
proctor discover -c examples/sample/proctor/proctor.yaml
```

runs `proctor/discovery.yaml` ([Discovering cases](../../docs/guides/discovery.md)) against a stack it starts from a copy of the checkout, with the same scripts:

- `cases` generates names for `USR-T01` within what the API accepts.
- `checkpoints` checks the invariant after each prefix of `USR-STATE-01`'s steps, a user renamed twice.
- `implications` checks that every read of `USR-T01` that answers 200 says `Fetched user successfully`, and that every rename of `USR-STATE-01` answers 200 with the user.
- `sequences` runs sequences of create, rename and read made of `USR-SEQ-01`'s steps, whose delete stays outside `operations` since a read can't follow it.
- `faults` makes the avatar service answer 503 to USR-001 and USR-002, and wait 3 seconds before it answers USR-002, which both must still pass, since a read without an avatar still answers 200; and answer 503 to AVT-001, which must notice it.

On the unchanged sample it finds nothing and exits 0 after about ten minutes on an idle machine; its `budget.wall` of `30m` leaves room for a busy CI runner, where the campaign ends INCONCLUSIVE (exit 2) only when it runs out of time. `USR-STATE-01`, `USR-SEQ-01` and `AVT-001` also run with the others in `proctor run`.

The committed campaign leaves out `differential`, since its reference is an image you build first. To compare this checkout with a build of another commit, such as `main`, which is a regression baseline that says what changed, not which side is right ([Comparing with a reference](../../docs/guides/discovery.md#comparing-with-a-reference)), build that commit's app as a local image, add a `differential` to the campaign, run discover, and restore the campaign:

```sh
git worktree add /tmp/sample-base main
docker build -t sample-app:base /tmp/sample-base/examples/sample
cat >> examples/sample/proctor/discovery.yaml <<'EOF'
differential:
  reference: { environment_var: { APP_IMAGE: sample-app:base } }
  compare: [$.status, $.body.data.name]
  cases: [USR-T01]
EOF
proctor discover -c examples/sample/proctor/proctor.yaml
git checkout examples/sample/proctor/discovery.yaml
git worktree remove /tmp/sample-base
```

The reference runs as a second instance, which `instances.max: 2` in `proctor.yaml` allows, Compose project `proctor-sample-<n>` on ports 10 higher for each instance number after 1, where `up.sh` starts `APP_IMAGE` as the app instead of building it ([Comparing with a reference](../../docs/guides/discovery.md#comparing-with-a-reference)).

## Your own driver

The sample uses only official drivers: `kafka` subscribes to `sample-users` before each write and reads the events that arrive, as [Kafka checks](../../docs/reference/drivers/brokers.md#kafka-checks) describes. To check something no official driver reaches, write a [repository driver](../../docs/guides/repository-drivers.md#writing-a-driver) in any language: [`examples/driver-python/`](../driver-python/proctor/proctor.yaml) is one in a single Python file, which runs against this sample's app: `proctor run -c examples/driver-python/proctor/proctor.yaml`, whose `up` starts the sample's `app` service, with what it depends on, as Compose project `proctor-driver-python-<n>` on ports 20480, 21480, 22480, 23480 and 24480, each 10 higher for each instance number after 1, so it never meets a run of the sample's own suite, and whose `down` stops that stack.
