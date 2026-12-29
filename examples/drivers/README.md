# Drivers end to end

These three suites run official drivers that no example application uses against the real thing, so CI catches a driver that breaks against a real server. A Compose stack starts the servers, and a small writer script, simulators and a fake written by hand stand in for an application. CI's `drivers` job runs all three, on every pull request.

| Suite | What it checks | Passes when |
|---|---|---|
| [`proctor/`](proctor/) | Each driver's main reads and acts, and each driver's proofs | The run passes, and every proof is `proven` but those a simulator target or the cli driver's sandbox can't prove |
| [`failures/`](failures/) | A failure each driver must report as ERROR, such as a MySQL query past its timeout, an SQLite read its authorizer refuses, an oidc login for a user the simulator lacks, a desktop step on a window that isn't open, a line a fake written by hand recorded wrongly, or a gRPC call the server answers too late | Every scenario is ERROR at the step, with the cause and the message CI expects (exit 2) |
| [`refused/`](refused/) | Each database and broker driver given a user that can write, and PostgreSQL also a role that row-level security hides rows from and one that can run a `SECURITY DEFINER` function | Each read-only proof fails, Redis's is `unproven`, and nothing runs (exit 4) |

What `proctor/` covers:

- `mysql` against MySQL 26.7 and MariaDB 13.1, `mongodb`, `cassandra` with password authentication and roles, `sqlite` on a file in the instance's folder, and `redis` with keys, Pub/Sub and a master found through Sentinel. A cli `writer` command stores each row, document or key through the server's own client, and the driver then reads it.
- `rabbitmq`: publish, subscribe and queue depth through the management API.
- `grpc` with unary and server-streaming calls against `proctor-sim grpc`, a fake driver of mode `grpc` reading those calls and failing one, a fake driver of mode `oidc` with an authorization code login through the `http` driver, and a fake driver of mode `custom` reading what a Python fake written by hand recorded.
- `desktop` in a session built from [`drivers/desktop/image/`](../../drivers/desktop/image/), with a GTK window ([`desktop/`](desktop/)).
- `cli` with a `container` in its binding, next to one that runs on this machine: each scenario gives both the same command, such as one that exits while a child still holds its output, and expects the same answer.
- A repository driver given only as an image pinned by digest: `up.sh` builds the [Python example driver](../driver-python/) into an image, pushes it to a local registry, and writes a small repository that pins it. It removes the image from Docker's own images, so a cli step that runs that repository's suite locally and in an authoritative rehearsal pulls it from the registry. Another repository pins a digest the registry doesn't hold, and its run must stop before any step, naming the image it can't pull.

The gRPC simulator answers neither client-streaming nor bidirectional calls, so those calls of the `grpc` driver aren't covered here.

## Running them

They need Docker with Compose, Go, `python3`, `curl` and `git`, and listen on `127.0.0.1` ports 25306, 25307, 27000, 27432, 27672, 27673, 28379, 28380, 29017, 30196 to 30199 and 31042. From the repository's root:

```sh
scripts/build.sh /tmp/proctor-bin
export PATH="/tmp/proctor-bin:$PATH" PROCTOR_NO_UPDATE_CHECK=1
proctor run -c examples/drivers/proctor/proctor.yaml
proctor run -c examples/drivers/failures/proctor.yaml
proctor run -c examples/drivers/refused/proctor.yaml
```

The first `up` builds the desktop images and waits for Cassandra, which takes a few minutes. Each `down` stops the stack and leaves its containers and volumes for the next `up`; remove them with:

```sh
docker compose -f examples/drivers/compose.yaml down -v
```

The credentials in [`init/`](init/) and the scripts are for these throwaway containers only.
