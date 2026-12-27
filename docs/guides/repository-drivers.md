# Repository drivers

A driver doesn't have to ship with Proctor. In short:

1. Write it in any language that reads and writes JSON lines, as [Driver protocol](../reference/driver-protocol.md) describes ([Writing a driver](#writing-a-driver)).
2. Keep its source in `proctor/drivers/<name>/`, and declare its `command`, `image` and `operations` in `proctor.yaml`.
3. Pin the image's digest with `proctor drivers pin` ([Pinning](#pinning)).
4. Merge the driver before the specifications that use it: an authoritative run takes it from the base commit ([In authoritative mode](#in-authoritative-mode)).

Declare how it runs in `proctor.yaml`:

```yaml
drivers:
  k8s:
    command: [python3, driver.py]
    image: python:3.13-slim@sha256:<64 hex digits>
    operations: { pods: observe, events: observe }
    policy: { namespaces: [payments] }
```

- The source sits in the driver's folder, `drivers/<name>/` beside `proctor.yaml`, so `proctor/drivers/k8s/` here; a driver kept anywhere else moves there, named as in `drivers`. It is inside the protected root, so a change to it is a protected change a code owner reviews, and its files are what runs. It holds only regular files and folders, and no `.gitattributes` or `.gitignore` ([What Proctor refuses](#what-proctor-refuses)).
- `command` is the program and its arguments, run with no shell, with the driver's folder as the working folder: `[python3, driver.py]`, `[node, main.js]`, `[go, run, ./cmd/proctor-driver-k8s]` or `[bin/proctor-driver-k8s]`. Its first element is a program on `PATH`, or a path inside the folder.
- `image` is a container image pinned by digest, `<name>[:<tag>]@sha256:<digest>`, that `command` runs in: a runtime such as `python:3.13-slim`, `node:24-slim` or `golang:1.27.5`. [`proctor drivers pin`](#pinning) writes the digest. Without `command`, the image is the whole driver and its entrypoint runs ([A published driver image](#a-published-driver-image)).
- `operations` lists every operation of the driver as `act`, `observe` or `compute`; `by_args` isn't accepted, and the driver's `hello` must list exactly these.
- A repository driver has `command`, `image` or both, and no `official` (exit 3, INT-12). Every form runs in authoritative mode too ([What runs where](#what-runs-where)).

The protocol is [Driver protocol](../reference/driver-protocol.md); [`examples/driver-python/`](../../examples/driver-python/proctor/proctor.yaml) is a project with a driver in one Python file. A driver can also read functions of another language for `proctor prove` ([Language programs](../reference/language-programs.md)).

## Three ways to run a driver

`command` and `image` give three forms. Start with `command` and `image` together, and use another only when its reason applies:

```yaml
drivers:
  k8s:
    command: [python3, driver.py]
    image: python:3.13-slim@sha256:<64 hex digits>
    operations: { pods: observe }
  containers:
    command: [python3, driver.py]
    operations: { exec: act }
  shared:
    image: ghcr.io/acme/proctor-driver-shared@sha256:<64 hex digits>
    operations: { read: observe }
```

| Form | What runs | Choose it when | What a reviewer approves |
|---|---|---|---|
| `command` and `image` (`k8s`) | The source in `drivers/k8s/`, on this machine in a local run and in the pinned image in an authoritative run | The runtime must be the same on every machine and every run; this is the default | The source and the runtime's digest |
| `command` only (`containers`) | The source in `drivers/containers/`, with the runtime of whichever machine runs Proctor | The driver needs the host's tools, such as `docker exec` into the environment's containers or a socket on the host | The source; the CI workflow, which is protected too, decides the runtime |
| `image` only (`shared`) | The image's entrypoint, with nothing of the repository mounted | The driver's code can't live in the driver's folder, such as one driver shared by several repositories, or needs what no runtime image holds | Only a digest: they trust whoever built the image |

Each row's details are in [What runs where](#what-runs-where) and [A published driver image](#a-published-driver-image).

## What runs where

| Command | Runs |
|---|---|
| `validate`, a local `run`, `run --instances N`, `mutate`, `discover`, `approve` | `command` on this machine, in the working tree's driver folder, with [this machine's environment](#a-command-on-this-machine). With `--drivers-in-images`, `command` in `image`, with the working tree's folder mounted read-only, as an authoritative run does; a driver without `image` is then refused (exit 3). A driver with only `image` runs its image. |
| `run --authoritative`, with or without `--rehearse` | The base commit's `command`, `image` and `operations`, with the base commit's folder, copied from its Git objects, never the tested commit's ([In authoritative mode](#in-authoritative-mode)): in `image` when the base gives one, else `command` on this machine with a new `HOME` and `TMPDIR` |
| `diff` | Reads Git objects only; no driver starts |

So the source that runs in an authoritative run is always the base's reviewed folder, and `image` decides where its runtime comes from:

- **Without `image`**, the runtime is the CI machine's: whatever `python3`, `node` or `go` the job's `PATH` holds, so the workflow file decides it; an authoritative run looks it up only in folders outside the checkout and the binding's program folders, and gives the driver that `PATH` (MODE-09, [Authoritative mode](ci-github.md#authoritative-mode)). That file is under `.github/`, which is always protected, so a code owner reviews a change to it, and the report's `trust.workflow_changed` says when the workflow that ran isn't the base's. Choose this for a driver that needs the host's tools, such as one that runs `docker exec` against the environment's containers or reaches a socket on the host, which a runtime image doesn't have.
- **With `image`**, the runtime is pinned by digest too, and the driver sees nothing of the host but its folder and the network. Choose this when the runtime must be the same on every machine and every run.

A local run executes the working tree's code, so it proves nothing about review and needs no pin: its `drivers[].origin` is `command`, or `image` for a driver in its image. Each instance of the environment starts its own drivers.

A driver gets `--start-timeout` (3 minutes unless given, on `run`, `validate`, `mutate`, `discover`, `approve` and `drivers pin`) to start and answer `hello` each time it starts, so one that builds when it starts, such as `go run`, has time to; every call after that has the call timeout. The `Drivers:` lines of `validate` and `run`, `drivers pin` and the report's `drivers[].start_ms` give how long it took, the slowest start of the run, so you can set `--start-timeout` from what you see. A cold build of a small Go driver in `golang:1.27.4` took 6 s on an 8-core Mac, and of one with a Kafka client among its modules 35 s; with the [kept home folder](#the-container) a later local run starts it in under half a second.

### A command on this machine

`command` on this machine gets only `PATH`, `HOME`, `TMPDIR` and, when they are set, Docker's `DOCKER_HOST`, `DOCKER_CONTEXT`, `DOCKER_CONFIG`, `DOCKER_CERT_PATH`, `DOCKER_TLS_VERIFY` and `XDG_RUNTIME_DIR`, the ones Proctor's own `docker` calls get, so a driver that runs `docker` reaches the same daemon on a host with rootless Docker, colima or a remote daemon. In a local run `HOME` and `TMPDIR` are Proctor's own. In an authoritative run they are folders Proctor makes for the driver and removes at the end, so no cache or configuration the tested commit could have written feeds it, and Docker's own configuration in your home folder, such as its current context, isn't read: set `DOCKER_HOST` in the job when the daemon isn't at the default socket.

No other variable is passed, Go's `GOTOOLCHAIN`, `GOPROXY` and `GOFLAGS` included. A runner whose Go is older than a Go driver's `go` line makes `go` download a newer toolchain when the driver starts, which counts against `--start-timeout` and needs the network: install the Go the driver's `go` line names in the job, as `actions/setup-go` with `go-version-file` does, or give the driver `image`.

## The driver's dependencies

In an authoritative run the driver has its base folder, and its image or this machine's programs, so everything it loads comes from one of them:

- **In the folder:** the standard library, vendored code (Go's `vendor/`, after `go mod vendor`), a committed `node_modules` or a single bundled file. They are reviewed with the rest, and the driver starts without the network.
- **Fetched at start, pinned by hash in the folder:** a Go driver's modules checked against `go.sum`, `npm ci` with `package-lock.json`, `pip install --require-hashes`. The container has the host's network, so this works, and the hashes in the reviewed folder say what may arrive.
- **In the image:** what the runtime image ships, or a [published driver image](#a-published-driver-image).
- **On this machine,** for a driver without `image`: the programs on the job's `PATH`, which the workflow installs.

Proctor can't stop a driver from downloading unpinned code, such as `npm install` without a lock file; that shows in the folder, and review refuses it. A Go `replace` to a folder outside the driver's folder fails in the container unless the module is vendored.

## Pinning

`proctor drivers pin [NAME…]` reads the tag of each repository driver's `image`, or each one named, from its registry with `docker buildx imagetools inspect`, and takes the digest of what the tag names now, a multi-platform index for the official runtime images. It pulls that digest, starts the driver in it with the working tree's folder, checks its `hello` (INT-24, INT-21) and writes `<name>:<tag>@sha256:<digest>` into `image`, changing nothing else in `proctor.yaml`. A driver that doesn't start, or answers with another protocol version or other operations, writes nothing (exit 2 or 3). For a new driver, write the tag, such as `image: python:3.13-slim`, and run `pin`; to move to a newer runtime, change the tag and run it again.

`pin` is refused when `CI` or `GITHUB_ACTIONS` is set (exit 3), since a digest a job writes would accept whatever the tag named when the job ran. `proctor diff` lists a changed image as `driver_image_changed`, which a code owner reviews. The [Command reference](../reference/cli.md#commands) lists its exit codes.

## The container

A driver in its image, with `--drivers-in-images`, in an authoritative run or from `pin`, runs as:

```text
docker run -i --pull never --name proctor-driver-<random> --label proctor.driver=<name>
  --network host --read-only --cap-drop ALL --security-opt no-new-privileges --init --user <uid>:<gid>
  --mount <home>:/proctor-home --mount <tmp>:/tmp --mount <driver folder>:/repo/<folder>,readonly
  --env HOME=/proctor-home --env TMPDIR=/tmp --workdir /repo/<folder> <image> <command…>
```

- Proctor pulls the image by digest when it isn't present, with Docker's own credentials, before any driver starts; a pull that fails exits 2. Docker checks what it pulls against the digest.
- It has the host's network, so the binding's addresses, such as `127.0.0.1:<port>`, mean what they mean for `command` on the host. On Docker Desktop, a port another container publishes is reachable at `127.0.0.1`; a service listening on the Mac itself is reachable there only with the setting **Enable host networking** turned on, and otherwise at `host.docker.internal`. Chrome's DevTools endpoint refuses a `Host` header that is a name, so give a browser's endpoint by IP address or as `localhost`, never as `host.docker.internal`.
- It sees none of this machine's files but its folder, read-only. `TMPDIR` is a folder of its own per instance, kept across its restarts in the run, so the state of [a driver that serves](../reference/driver-protocol.md#a-driver-that-serves) survives a restart, and removed after the run. It gets no other variable; secrets come in `configure`.
- `HOME` is one folder per driver for the whole run, shared by its instances and by the start that checks the steps and the one that runs them, so Go's build cache, which Go keeps safe for concurrent use, is built once. Local runs, `validate`, `mutate`, `discover`, `approve` and `drivers pin` keep it between runs in your cache folder (`~/.cache/proctor/driver-homes/` on Linux, `~/Library/Caches/proctor/driver-homes/` on macOS), one per repository, driver and image, so the next run starts warm; `proctor drivers clean` removes them. An authoritative run, a rehearsal included, never uses them: it makes a new `HOME` and removes it at the end, since Go trusts its build cache and a cache the tested commit's driver code wrote could feed the base's build.
- On close Proctor sends `shutdown` and gives the driver 10 s to exit, since `docker run` and a `go run` cleaning its cache take time after the driver itself exits; then, on a timeout or a failure, it kills the `docker run` and removes the container. A watcher process removes the run's containers if `proctor` itself is killed.

`command` on this machine runs as Proctor's user, with that user's files and network, and on a timeout, a failure or close Proctor stops it: on Unix with every process still in its process group, so a process that leaves the group keeps running; on other systems only the driver itself. The cli driver's commands run as Proctor's user too (see [CLI checks](../reference/drivers/programs.md#cli-checks)). Review a driver's source as you would the application's.

## What Proctor refuses

Proctor refuses:

- an entry with `official` and `command` or `image`, an empty `command`, an element of it that is empty or holds `${`, a first element that is a path outside the driver's folder, an `image` not pinned by digest, and missing `operations` (exit 3, INT-12);
- with `--drivers-in-images`, a driver without `image` (exit 3, INT-12): the message suggests an image for the program `command` starts, such as `golang:1.27`, the Go line this `proctor` was built with, for `go`, `python:3.13-slim` for `python3` or `node:24-slim` for `node`, to pin with `proctor drivers pin`, or else running without the flag, so `command` runs on this machine, and in an authoritative run the base's `command` runs on the CI machine ([What runs where](#what-runs-where));
- a driver folder that holds a symbolic link, a submodule or anything but regular files and folders, a `.gitattributes` or `.gitignore` file at any depth, or more than 256 MiB: in the working tree for `validate`, `run`, `approve`, `mutate`, `discover` and `drivers pin`, in a commit for `validate --commit` and an authoritative run, and at the base for an authoritative run (exit 4, INT-21); a missing folder for `command` on this machine exits 2. Every such file is reported, the first ten by name; `.gitattributes` and `.gitignore` files in one finding per folder, with one `find <folder> \( -name .gitattributes -o -name .gitignore \) -delete` that deletes them all;
- a driver that speaks another protocol version than this `proctor`'s, when it starts (exit 3, INT-24; see [Versions](../reference/driver-protocol.md#versions));
- a driver whose `hello` doesn't list exactly the operations in `operations`, with the same kinds (exit 3, INT-21);
- a driver that answers `no_state_change` for a step, which only official drivers may (exit 3, INT-21), so every act on a repository driver needs a state check;
- a driver that answers `outside_application` for a step, which only official drivers may (exit 3, INT-21), so an invariant on a repository driver keeps its `app_logs` waits;
- a driver that answers `shows` for a step that acts (exit 3, INT-21), since `shows` says what a read shows;
- a driver that answers `timeout_ms` for a step that isn't positive or comes without `timeout_from` (exit 3, EXE-01).

No repository driver starts while an INT-12 or INT-21 finding stands. `validate` and `run` say so for each one, and skip the checks built on its descriptions of steps until it starts: an act whose later steps include one on it gets no EXE-07, since that step may be the act's state check.

## In authoritative mode

An authoritative run, and its [rehearsal](ci-github.md#rehearsing-a-run), never runs the tested commit's driver. It takes the driver's `command`, `image` and `operations` from the base commit's `proctor.yaml`, with the tested commit's policy, and copies the base's driver folder from its Git objects into a new folder outside the checkout. With the base's `image`, it runs `command` in that image with the copy mounted read-only, as [The container](#the-container) shows. Without one, it runs the base's `command` on this machine, as its own process group, in the copy, with a new `HOME` and `TMPDIR` ([A command on this machine](#a-command-on-this-machine)). Either way the code that runs is the reviewed source on the base branch, byte for byte. The copy of the base's protected root is the one the driver gets.

The report gives each driver's `source_commit`, the base commit its folder came from, and either `image` and `platform`, the pinned runtime it ran in, or `host_program`, the program on this machine's `PATH` its `command` started, such as `/usr/bin/python3`; the `Drivers:` line says `in image …` or `on this machine (python3 is /usr/bin/python3)`.

### What a driver on this machine may read

A driver without `image` runs as Proctor's user, so it can read any file that user can, the checkout included. Proctor takes the driver's source, the specifications and the policy from Git objects, but it can't see which files the driver opens. A driver that reads the application's files from the checkout judges what is on the disk, which in a rehearsal may hold changes nobody committed. So a driver on this machine should read only its own folder and what the binding gives it, the running application above all; one that must not reach the checkout at all needs `image`.

Before the first scenario and after the last, an authoritative run or rehearsal with such a driver compares the checkout with the tested commit. When `HEAD` is another commit, or a file is changed, missing or added and not ignored by a committed `.gitignore` file, the driver's line says `the checkout isn't the tested commit`, a `NOT THE COMMIT` line names the first difference, and the report gives it in the driver's `checkout_differs`. The run isn't refused, since the driver may not read the checkout: its result and exit code stay as they are. If the driver does read it, commit or remove the change and run again.

### Drivers the tested commit changes

When the tested commit changes the driver's `command`, `image`, `operations` or a file in its folder, the report lists it in `trust.repository_drivers_from_base`, and the change takes effect once merged, so merge it before the specifications that need it. A driver the base doesn't have isn't started: it is listed in `trust.repository_drivers_not_in_base`, and every scenario that uses it is NOT_RUN `driver_not_in_base` (exit 2), so the run can't pass. A driver with `image` needs Docker in the job, as the reference workflow's runners have.

## Protocol upgrades

An authoritative run starts the base's driver with the `proctor` the workflow installs. When a Proctor release speaks another [protocol version](../reference/driver-protocol.md#versions), upgrade in two pull requests, merged one after the other:

1. Move the driver to the new protocol: make the changes the new release's [Driver protocol](../reference/driver-protocol.md) page describes and answer `hello` with the new number, or answer it with whichever of the two versions Proctor sends. Its own run uses the old `proctor` and the base's driver, so it passes.
2. Move the workflow to the new release. It runs the new `proctor` with the driver the first pull request merged.

Between the two merges, other pull requests' runs fail INT-24, unless the driver speaks both versions; a merge queue holding the two in order avoids that.

## A published driver image

A driver that needs what neither its folder nor a runtime image holds, such as native libraries, or that lives outside the protected root, can ship as an image of its own: give `image` without `command`, and its entrypoint runs, with nothing mounted. Build and push it for each platform your runners use, such as `docker buildx build --platform linux/amd64,linux/arm64 --push -t ghcr.io/acme/shop/proctor-driver-k8s:main .`, then run `proctor drivers pin k8s`. The digest then says which image runs, but not what source built it: a code owner approving a new digest trusts whoever built it, unless the image comes from a workflow on the default branch with a provenance attestation, which `gh attestation verify oci://<image> --repo <owner>/<repo>` checks. An authoritative run starts such a driver from the base's digest as above, and a private image needs `docker login` in the job.

## Writing a driver

Write a program that answers the [Driver protocol](../reference/driver-protocol.md) on stdin and stdout and logs to stderr.

### In any language

Copy [`examples/driver-python/proctor/drivers/status/driver.py`](../../examples/driver-python/proctor/drivers/status/driver.py), a driver in one Python file with only the standard library: one `observe` operation that sends a GET to a path its policy allows. Its project, [`examples/driver-python/`](../../examples/driver-python/proctor/proctor.yaml), runs it with `command: [python3, driver.py]` in a pinned `python:3.13-slim`. The protocol reference's tables are what a driver in another language implements; Proctor checks every answer strictly, so a missing method, a misspelt member or an extra one shows at once in `proctor validate`.

### In Go

A Go driver needs only the standard library, and implements the same tables as a driver in any other language. Read each request as one line of stdin with a `bufio.Scanner` whose buffer holds the protocol's longest line, 16 MiB, decode it with `encoding/json`, and write each answer as one line of stdout with a `json.Encoder`, which ends each value with `\n` and, on `os.Stdout`, writes it at once. Log to stderr, as the `log` package does, and keep everything else, such as a module that prints, off stdout. The loop, as in the Python driver:

```go
type rpcError struct {
    Code    int    `json:"code"`
    Message string `json:"message"`
    Data    struct {
        Cause   string `json:"cause"`
        Lasting bool   `json:"lasting"`
    } `json:"data"`
}

func main() {
    in := bufio.NewScanner(os.Stdin)
    in.Buffer(nil, 17<<20)
    out := json.NewEncoder(os.Stdout)
    for in.Scan() {
        var req struct {
            ID     int64           `json:"id"`
            Method string          `json:"method"`
            Params json.RawMessage `json:"params"`
        }
        if err := json.Unmarshal(in.Bytes(), &req); err != nil {
            log.Fatalf("unreadable request: %v", err)
        }
        answer := map[string]any{"jsonrpc": "2.0", "id": req.ID}
        if result, rpcErr := handle(req.Method, req.Params); rpcErr != nil {
            answer["error"] = rpcErr
        } else {
            answer["result"] = result
        }
        if err := out.Encode(answer); err != nil {
            log.Fatal(err)
        }
        if req.Method == "shutdown" {
            return
        }
    }
    if err := in.Err(); err != nil {
        log.Fatal(err)
    }
}
```

`handle` answers each method of [Messages](../reference/driver-protocol.md#messages) with a value that encodes to exactly the members its table lists, or with an error of [Requests and answers](../reference/driver-protocol.md#requests-and-answers), such as code `-32601` for a method it doesn't know. Keep the module in `drivers/<name>/`, and run it with `command: [go, run, ./cmd/proctor-driver-<name>]`, with `image: golang:1.27.5`, pinned, or without `image` on the job's Go ([What runs where](#what-runs-where)). A driver that requires other modules, such as a client for the system it reads, needs them in the folder or pinned there: run `go mod vendor` so it builds without the network, or keep `go.sum` so the modules it downloads at start are checked. A `replace` to a folder outside the driver's folder works only vendored.

Vendored code is part of the protected folder, so read what `go mod vendor` brings in:

- It copies third-party modules' `.gitattributes` and `.gitignore` files, which Proctor refuses in a driver's folder (INT-21): a `.gitattributes` such as `* text=auto eol=lf` gives the files below it attributes that INT-14 refuses, and a `.gitignore` can keep a file the driver needs out of Git, so the base's folder an authoritative run copies differs from the one your local runs use. Delete them after each `go mod vendor`, such as with `find vendor \( -name .gitattributes -o -name .gitignore \) -delete`.
- It can bring a module's agent instruction files, such as `CLAUDE.md` or `AGENTS.md`, into the protected root, where a coding agent working in the repository may read them as instructions. Delete those too, or check that your agent doesn't read below `vendor/`.
- Every vendored file is protected, so a module bump shows each changed file in `proctor diff` and needs a code owner's review, as the driver's own source does.

`command` may also name a program you build yourself, such as `[bin/proctor-driver-<name>]`, with `bin/` ignored by a `.gitignore` outside the driver's folder, for local runs only: the base's folder in an authoritative run holds no build.
