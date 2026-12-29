# Example: an environment in plain shell

An environment whose `up` and `down` scripts are a few lines of POSIX `sh` and nothing else ([Environments](../../docs/guides/environments.md)): a local AWS emulator, Moto, as a Compose project of the instance with a DynamoDB table made in `up`, and a stand-in status service, `proctor-sim http`, started as a process of the instance. Two scenarios check them, so `proctor run` shows the scripts starting, waiting for and stopping both, on one instance or two.

| Path | Contents |
|---|---|
| `proctor/proctor.yaml` | The `dynamodb` and `http` drivers, the `http` one with `sim_target: true`, since the status service it checks is itself a simulator ([Simulators standing in for the application](../../docs/reference/drivers/fakes.md#simulators-standing-in-for-the-application)), and `environment` with `up`, `down`, two instances at most |
| `proctor/env/up.sh` | Checks that `curl`, `docker` and `proctor-sim` are on `PATH`, takes two ports of the instance, starts the emulator and waits for its health check, points every AWS variable at it and checks it answers for the emulator's account, makes the `notes` table, starts and waits for the status service, writes the emulator's dummy keys to `PROCTOR_ENV_FILE` and the binding to the instance's folder |
| `proctor/env/down.sh` | Stops the status service and takes the instance's Compose project down |
| `proctor/environments/aws.compose.yaml` | The emulator, `motoserver/moto` pinned by digest, published on `127.0.0.1` only |
| `proctor/environments/status.yaml` | The status service's one route |
| `proctor/specs/` | A note written to the emulator and read back, and the status service's answer |

## Run it

You need Git, Go, Docker with Compose v2 and curl. Run every command from the root of Proctor's checkout.

1. Build Proctor, its drivers and its simulators, and put them first on `PATH`:

   ```sh
   scripts/build.sh /tmp/proctor-bin
   export PATH="/tmp/proctor-bin:$PATH" PROCTOR_NO_UPDATE_CHECK=1
   ```

2. Validate and run:

   ```sh
   proctor validate -c examples/environment/proctor/proctor.yaml
   proctor run -c examples/environment/proctor/proctor.yaml --instances 1
   ```

   `run` starts instance 1, `env-example-01`: the emulator as the Compose project `env-example-01` on `127.0.0.1:20000` and the status service on `127.0.0.1:20001`. When another program on the machine holds those ports, `export ENV_EXAMPLE_PORT_BASE=30000` moves every instance's ports up, `up`'s and `down`'s alike. Both scenarios pass, and `down` stops the service and takes the project down. `up.log` and `down.log` in `$TMPDIR/proctor-instances/env-example/01/` hold what the scripts printed.

3. Run on two instances at once:

   ```sh
   proctor run -c examples/environment/proctor/proctor.yaml --instances 2
   ```

   Without `--instances`, Proctor chooses how many to start, here two when the computer has the cores and the memory ([How many instances](../../docs/guides/parallel-instances.md#how-many-instances)). Instance 2 takes ports 20100 and 20101 and the project `env-example-02`, so the two never share the emulator or the service.

4. Keep an instance up, and run against it as often as needed:

   ```sh
   proctor env up -c examples/environment/proctor/proctor.yaml
   proctor validate -c examples/environment/proctor/proctor.yaml --reuse-instance 1
   proctor run -c examples/environment/proctor/proctor.yaml --reuse-instance 1
   proctor env down -c examples/environment/proctor/proctor.yaml
   ```

   `env up` starts instance 1 as `run` does and leaves it up, printing its folder and the commands to validate, run and stop it; a `run` started meanwhile takes instance 2 ([Keep an environment up](../../docs/guides/environments.md#keep-an-environment-up)).

The emulator's keys, `emulatorlocal` and `emulator-local-not-a-secret`, are dummies that real AWS refuses. `up` sends nothing to an endpoint that doesn't answer for the emulator's account, `000000000000` ([A local AWS emulator](../../docs/guides/environments.md#a-local-aws-emulator)).
