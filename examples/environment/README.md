# Example: an environment built with the kit

An environment whose `up` and `down` scripts use the [environment kit](../../docs/guides/environments.md) and nothing else: a local AWS emulator from the kit's recipe with a DynamoDB table made in `up`, and a stand-in status service, `proctor-sim-http`, started as a process of the instance. Two scenarios check them, so `proctor run` shows the kit starting, waiting for, recording and stopping both, on one instance or two.

| Path | Contents |
|---|---|
| `proctor/proctor.yaml` | The `dynamodb` and `http` drivers, the `http` one with `sim_target: true`, since the status service it checks is itself a sim ([Fakes standing in for the application](../../docs/reference/drivers/fakes.md#fakes-standing-in-for-the-application)), and `environment` with `up`, `down`, two instances at most and `parallel_safe` |
| `proctor/env/up.sh` | Checks with `proctor_need` that `curl`, Docker with Compose 2.20 or later and `proctor-sim-http` are there, takes two ports of the instance, starts the emulator with `proctor_aws_up`, makes the `notes` table, starts and waits for the status service, writes the emulator's dummy keys to `PROCTOR_ENV_FILE` and the binding to the instance's folder |
| `proctor/env/down.sh` | `proctor_stop_all` |
| `proctor/environments/status.yaml` | The status service's one route |
| `proctor/specs/` | A note written to the emulator and read back, and the status service's answer |

## Run it

You need Git, Go, Docker with Compose v2, curl, and `setsid` or `perl`. Run every command from the root of Proctor's checkout.

1. Build Proctor, its drivers and its simulators, and put them first on `PATH`:

   ```sh
   scripts/build.sh /tmp/proctor-bin
   export PATH="/tmp/proctor-bin:$PATH" PROCTOR_NO_UPDATE_CHECK=1
   ```

2. Validate and run:

   ```sh
   proctor validate -c examples/environment/proctor/proctor.yaml
   proctor run -c examples/environment/proctor/proctor.yaml
   ```

   `run` starts instance 1, `kit-example-1`: the emulator as the Compose project `kit-example-1-aws` on `127.0.0.1:20000` and the status service on `127.0.0.1:20001`. Both scenarios pass, and `down` stops the service and takes the project down. `up.log` and `down.log` in `$TMPDIR/proctor-instances/kit-example/1/` say what the kit did:

   ```text
   proctor kit: started the Compose project kit-example-1-aws
   proctor kit: http://127.0.0.1:20000 is the emulator's account 000000000000
   proctor kit: started status (pid 4242), its output in .../kit-example/1/state/logs/status.log
   proctor kit: http://127.0.0.1:20001/v1/status answers HTTP 200 (status)
   ```

3. Run on two instances at once:

   ```sh
   proctor run -c examples/environment/proctor/proctor.yaml --instances 2
   ```

   Instance 2 takes ports 20100 and 20101 and the project `kit-example-2-aws`, so the two never share the emulator or the service.

4. Keep an instance up, and run against it as often as needed:

   ```sh
   proctor env up -c examples/environment/proctor/proctor.yaml
   proctor run -c examples/environment/proctor/proctor.yaml --instance 1
   proctor env down -c examples/environment/proctor/proctor.yaml
   ```

   `env up` starts instance 1 as `run` does and leaves it up, printing its binding and the two commands after it; a `run` started meanwhile takes instance 2 ([Keep an environment up](../../docs/guides/parallel-instances.md#keep-an-environment-up)).

The emulator's keys, `proctorkitlocal` and `proctor-kit-local-not-a-secret`, are dummies that only the emulator accepts. `up` sends nothing to an endpoint that doesn't answer for the emulator's account, `000000000000` ([A local AWS emulator](../../docs/guides/environments.md#a-local-aws-emulator)).
