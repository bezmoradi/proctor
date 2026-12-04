# Repository drivers

A driver doesn't have to ship with Proctor. Write one in any language that reads and writes JSON lines, keep its source in the repository, and declare how it runs in `proctor.yaml`:

```yaml
drivers:
  k8s:
    command: [python3, driver.py]
    image: python:3.13-slim@sha256:<64 hex digits>
    operations: { pods: observe, events: observe }
    policy: { namespaces: [payments] }
```

- The source sits in the driver's folder, `drivers/<name>/` beside `proctor.yaml`, so `proctor/drivers/k8s/` here. It is inside the protected root, so a change to it is a protected change a code owner reviews, and its files are what runs. It holds only regular files and folders.
- `command` is the program and its arguments, run with no shell, with the driver's folder as the working folder: `[python3, driver.py]`, `[node, main.js]`, `[go, run, ./cmd/proctor-driver-k8s]` or `[bin/proctor-driver-k8s]`. Its first element is a program on `PATH`, or a path inside the folder.
- `image` is a container image pinned by digest, `<name>[:<tag>]@sha256:<digest>`, that `command` runs in: a runtime such as `python:3.13-slim`, `node:24-slim` or `golang:1.27.4`. [`proctor drivers pin`](#pinning) writes the digest. Without `command`, the image is the whole driver and its entrypoint runs ([A published driver image](#a-published-driver-image)).
- `operations` lists every operation of the driver as `act`, `observe` or `compute`; `by_args` isn't accepted, and the driver's `hello` must list exactly these.
- A repository driver has `command`, `image` or both, and no `official` (exit 3, INT-12). An authoritative run needs `image`.

The protocol is [Driver protocol](../reference/driver-protocol.md); [`examples/driver-python/`](../../examples/driver-python/proctor/proctor.yaml) is a project with a driver in one Python file.

## What runs where

| Command | Runs |
|---|---|
| `validate`, a local `run`, `run --instances N`, `mutate`, `approve` | `command` on this machine, in the working tree's driver folder, with only `PATH`, `HOME` and `TMPDIR`. With `--drivers-in-images`, `command` in `image`, with the working tree's folder mounted read-only, as an authoritative run does. A driver with only `image` runs its image. |
| `run --authoritative`, with or without `--rehearse` | The base commit's `command`, `image` and `operations`, with the base commit's folder, copied from its Git objects and mounted read-only, never the tested commit's ([In authoritative mode](#in-authoritative-mode)) |
| `integrity`, `diff`, `validate --commit` | Reads Git objects only; no driver starts for those checks |

A local run executes the working tree's code, so it proves nothing about review and needs no pin: its `drivers[].origin` is `command`, or `image` for a driver in its image. Each instance of the environment starts its own drivers.

A driver gets `--start-timeout` (3 minutes unless given, on `run`, `validate`, `mutate`, `approve` and `drivers pin`) to start and answer `hello` each time it starts, so one that builds when it starts, such as `go run`, has time to; every call after that has the call timeout. A cold build of a small Go driver in `golang:1.27.4` took 15 s on an 8-core Mac, and of the sample's `kafka` driver 35 s.

## The driver's dependencies

In an authoritative run only the driver's folder and its image exist, so everything the driver loads comes from one of them:

- **In the folder:** the standard library, vendored code (Go's `vendor/`, after `go mod vendor`), a committed `node_modules` or a single bundled file. They are reviewed with the rest, and the driver starts without the network.
- **Fetched at start, pinned by hash in the folder:** a Go driver's modules checked against `go.sum`, `npm ci` with `package-lock.json`, `pip install --require-hashes`. The container has the host's network, so this works, and the hashes in the reviewed folder say what may arrive.
- **In the image:** what the runtime image ships, or a [published driver image](#a-published-driver-image).

Proctor can't stop a driver from downloading unpinned code, such as `npm install` without a lock file; that shows in the folder, and review refuses it. A Go `replace` to a folder outside the driver's folder fails in the container unless the module is vendored.

## Pinning

`proctor drivers pin [NAME…]` reads the tag of each repository driver's `image`, or each one named, from its registry with `docker buildx imagetools inspect`, and takes the digest of what the tag names now, a multi-platform index for the official runtime images. It pulls that digest, starts the driver in it with the working tree's folder, checks its `hello` (INT-24, INT-21) and writes `<name>:<tag>@sha256:<digest>` into `image`, changing nothing else in `proctor.yaml`. A driver that doesn't start, or answers with another protocol version or other operations, writes nothing (exit 2 or 3). For a new driver, write the tag, such as `image: python:3.13-slim`, and run `pin`; to move to a newer runtime, change the tag and run it again.

`pin` is refused when `CI` or `GITHUB_ACTIONS` is set (exit 3), since a digest a job writes would accept whatever the tag named when the job ran. `proctor diff` lists a changed image as `driver_image_changed`, which a code owner reviews. The [Command reference](../reference/cli.md#commands) lists its exit codes.

## The container

A driver in its image, with `--drivers-in-images`, in an authoritative run or from `pin`, runs as:

```text
docker run --rm -i --pull never --name proctor-driver-<random> --label proctor.driver=<name>
  --network host --read-only --cap-drop ALL --security-opt no-new-privileges --init --user <uid>:<gid>
  --mount <home>:/proctor-home --mount <tmp>:/tmp --mount <driver folder>:/repo/<folder>,readonly
  --env HOME=/proctor-home --env TMPDIR=/tmp --workdir /repo/<folder> <image> <command…>
```

- Proctor pulls the image by digest when it isn't present, with Docker's own credentials, before any driver starts; a pull that fails exits 2. Docker checks what it pulls against the digest.
- It has the host's network, so the binding's addresses, such as `127.0.0.1:<port>`, mean what they mean for `command` on the host. On Docker Desktop, `127.0.0.1` reaches the Mac only with the setting **Enable host networking** turned on; without it, use `host.docker.internal` in the binding for `--drivers-in-images` and `--rehearse`.
- It sees none of this machine's files but its folder, read-only. `HOME` is a folder of its own and `TMPDIR` one per instance, kept across its restarts in the run, so caches such as Go's build cache and the state of [a driver that serves](../reference/driver-protocol.md#a-driver-that-serves) survive a restart. Proctor removes them after the run. It gets no other variable; secrets come in `configure`.
- On a timeout, a failure or close, Proctor kills the `docker run` and removes the container. A watcher process removes the run's containers if `proctor` itself is killed.

`command` on this machine runs as Proctor's user, with that user's files and network, and on a timeout, a failure or close Proctor stops it: on Unix with every process still in its process group, so a process that leaves the group keeps running; on other systems only the driver itself. The cli driver's commands run as Proctor's user too (see [CLI checks](../reference/drivers.md#cli-checks)). Review a driver's source as you would the application's.

## What Proctor refuses

Proctor refuses:

- an entry with `official` and `command` or `image`, an empty `command`, an element of it that is empty or holds `${`, a first element that is a path outside the driver's folder, an `image` not pinned by digest, and missing `operations` (exit 3, INT-12);
- a driver folder that holds a symbolic link, a submodule or anything but regular files and folders, or more than 256 MiB: in the working tree for `validate`, `run`, `approve`, `mutate` and `drivers pin`, in a commit for `integrity`, `validate --commit` and an authoritative run, and at the base for an authoritative run (exit 4, INT-21); a missing folder for `command` on this machine exits 2;
- a driver that speaks another protocol version than this `proctor`'s, when it starts (exit 3, INT-24; see [Versions](../reference/driver-protocol.md#versions));
- a driver whose `hello` doesn't list exactly the operations in `operations`, with the same kinds (exit 3, INT-21);
- a driver that answers `no_state_change` for a step, which only official drivers may (exit 3, INT-21), so every act on a repository driver needs a state check;
- a driver that answers `outside_application` for a step, which only official drivers may (exit 3, INT-21), so an invariant on a repository driver keeps its `app_logs` waits;
- a driver that answers `shows` for a step that acts (exit 3, INT-21), since `shows` says what a read shows;
- a driver that answers `timeout_ms` for a step that isn't positive or comes without `timeout_from` (exit 3, EXE-01).

No repository driver starts while an INT-12 or INT-21 finding stands.

## In authoritative mode

An authoritative run, and its [rehearsal](ci-github.md#rehearsing-a-run), never runs the tested commit's driver. It takes the driver's `command`, `image` and `operations` from the base commit's `proctor.yaml`, with the tested commit's policy, copies the base's driver folder from its Git objects into a new folder outside the checkout, and runs `command` in `image` with that copy mounted read-only. So the code that runs is the reviewed source on the base branch, byte for byte, in the runtime its digest pins. With `--base-environment`, the copy of the base's protected root is the one the driver gets. The report gives each driver's `image`, `platform` and `source_commit`, the base commit its folder came from.

When the tested commit changes the driver's `command`, `image`, `operations` or a file in its folder, the report lists it in `trust.repository_drivers_from_base`, and the change takes effect once merged, so merge it before the specifications that need it. A driver whose base entry has no `image`, or that the base doesn't have, isn't started: it is listed in `trust.repository_drivers_image_not_in_base`, and every scenario that uses it is NOT_RUN `driver_image_not_in_base` (exit 2), so the run can't pass. The job needs Docker, as the reference workflow's runners have.

## Protocol upgrades

An authoritative run starts the base's driver with the `proctor` the workflow installs. When a Proctor release speaks another [protocol version](../reference/driver-protocol.md#versions), upgrade in two pull requests, merged one after the other:

1. Move the driver to the new protocol: a Go driver requires the new release's `protocol` module, and a driver of your own changes the number, or answers `hello` with whichever of the two versions Proctor sends. Its own run uses the old `proctor` and the base's driver, so it passes.
2. Move the workflow to the new release. It runs the new `proctor` with the driver the first pull request merged.

Between the two merges, other pull requests' runs fail INT-24, unless the driver speaks both versions; a merge queue holding the two in order avoids that.

## A published driver image

A driver that needs what neither its folder nor a runtime image holds, such as native libraries, or that lives outside the protected root, can ship as an image of its own: give `image` without `command`, and its entrypoint runs, with nothing mounted. Build and push it for each platform your runners use, such as `docker buildx build --platform linux/amd64,linux/arm64 --push -t ghcr.io/acme/shop/proctor-driver-k8s:main .`, then run `proctor drivers pin k8s`. The digest then says which image runs, but not what source built it: a code owner approving a new digest trusts whoever built it, unless the image comes from a workflow on the default branch with a provenance attestation, which `gh attestation verify oci://<image> --repo <owner>/<repo>` checks. An authoritative run starts such a driver from the base's digest as above, and a private image needs `docker login` in the job.

## Writing a driver

Write a program that answers the [Driver protocol](../reference/driver-protocol.md) on stdin and stdout and logs to stderr.

### In any language

Copy [`examples/driver-python/proctor/drivers/status/driver.py`](../../examples/driver-python/proctor/drivers/status/driver.py), a driver in one Python file with only the standard library: one `observe` operation that sends a GET to a path its policy allows. Its project, [`examples/driver-python/`](../../examples/driver-python/proctor/proctor.yaml), runs it with `command: [python3, driver.py]` in a pinned `python:3.13-slim`. The protocol reference's tables are what a driver in another language implements; Proctor checks every answer strictly, so a missing method, a misspelt member or an extra one shows at once in `proctor validate`.

### In Go

The Go module `github.com/bezmoradi/proctor/protocol` implements the protocol: `protocol.Serve` answers Proctor's messages on stdin and stdout and sends `os.Stdout` to stderr, and its `refs`, `schema` and `jsonpath` packages read references, check values against a schema and read paths as Proctor does. It needs Go 1.27.4 or later. Each Proctor release tags it `protocol/vX.Y.Z` with its own version; require the version of the release you run:

```sh
go get github.com/bezmoradi/proctor/protocol@v0.8.0
```

To start, copy [`protocol/cmd/proctor-driver-example/`](../../protocol/cmd/proctor-driver-example/main.go), a driver with one `observe` operation; the [sample's kafka driver](../../examples/sample/README.md) is a larger one. Keep the module in `drivers/<name>/`, and run it with `command: [go, run, ./cmd/proctor-driver-<name>]` and `image: golang:1.27.4`, pinned. Run `go mod vendor` there so it builds without the network, or keep `go.sum` so the modules it downloads at start are checked. A `replace` to a folder outside the driver's folder works only vendored. `command` may also name a program you build yourself, such as `[bin/proctor-driver-<name>]` with `bin/` ignored, for local runs only: the base's folder in an authoritative run holds no build.
