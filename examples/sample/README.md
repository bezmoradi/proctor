# Sample: Proctor end to end

A users API, with its tests and comments removed, and a `proctor/` folder that checks it. The API stores users in PostgreSQL, publishes an event to Kafka on every write, exports traces and logs over OTLP/HTTP, and requires a bearer token from its demo `POST /login`.

| Path | Contents |
|---|---|
| `compose.yaml` | The app, PostgreSQL, a single-node Kafka and `proctor-sim otel`, on `127.0.0.1` ports 18480, 15480, 19480 and 14318 |
| `db/proctor-reader.sql` | The read-only role the `postgres` driver checks with |
| `proctor/proctor.yaml` | The official drivers (`http`, `postgres`, `otel` and `kafka`), identities, relations, an environment invariant that no stored name is empty, longer than 100 characters or holds a control character, the app-log check, transcript scrubbing and mutation |
| `proctor/specs/` | Create, read, update, delete and list, the 400, 404, 422 and 401 answers, each write checked in the database and on Kafka, and one request's spans; `validation.yaml` holds three tables: names at the limits the API accepts (1 character, exactly 100 ASCII or multi-byte characters) read back exactly, names it refuses (empty, `null`, 101 characters, control characters) answered 422 with the rule they broke and nothing stored, and the list's page size for each `limit` (default 20, clamped to 100) |
| `proctor/approved/` | The approved transcript of USR-005 |
| `proctor/env/` | The environment scripts: `up.sh` builds and starts the stack as Compose project `proctor-sample`, logs in and writes the binding, and `down.sh` stops it and deletes its volumes |
| `proctor/mutants.yaml` | Three mutants, which `proctor mutate` builds and starts with the same scripts |

The login (`admin`, `sample-demo-password`), the JWT signing value and the trust authentication in `compose.yaml` are local demo values; never reuse them.

## Walkthrough

You need Git, Go 1.27.5 or later, Docker with Compose v2 and curl. Nothing else may use the stack's ports while it runs. Run every command from the root of Proctor's checkout.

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

   `validate` ends with `RESULT: PASSED (exit 0, local, non-authoritative)`. `run` runs `proctor/env/up.sh`, which builds and starts the stack, takes a token from the demo login and writes it, with the read-only database role's DSN, to the file Proctor names in `PROCTOR_ENV_FILE`, and writes the binding. The run lists the four official drivers with their checksums, proves that the database role can only read `users` (DB-04), passes all six scenarios and every row of the three tables, 23 in all, runs `proctor/env/down.sh`, which stops the stack, and ends with `RESULT: PASSED (exit 0, local, non-authoritative)`. To keep the stack up between runs while you look around, use `proctor env up -c examples/sample/proctor/proctor.yaml`, `proctor run -c examples/sample/proctor/proctor.yaml --reuse-instance 1` and `proctor env down -c examples/sample/proctor/proctor.yaml` ([Keep an environment up](../../docs/guides/environments.md#keep-an-environment-up)).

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

## Your own driver

The sample uses only official drivers: `kafka` subscribes to `sample-users` before each write and reads the events that arrive, as [Kafka checks](../../docs/reference/drivers/brokers.md#kafka-checks) describes. To check something no official driver reaches, write a [repository driver](../../docs/guides/repository-drivers.md#writing-a-driver) in any language: [`examples/driver-python/`](../driver-python/proctor/proctor.yaml) is one in a single Python file, which runs against this sample's app: `proctor run -c examples/driver-python/proctor/proctor.yaml`, whose `up` starts the sample's `app` service and whose `down` stops the stack.
