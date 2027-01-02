# Program, container and file drivers

The drivers for programs, containers and files: `cli`, `compose`, `docker` and `fs`.

## CLI checks

The `cli` driver runs a command the application ships, such as an admin tool or a migration status check, and checks its exit code and output, or starts one, such as a daemon, and works with it while it runs ([Processes](#processes)). Its policy declares each command by name:

```yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        user-count:
          program: proctor/checks/user-count.sh
          kind: observe
          targets: [users]
        reset-password:
          program: bin/admin
          args: [users, reset]
          kind: act
          targets: [users]
          extra_args: 1
          env: [DATABASE_URL]
          timeout: 30s
```

```yaml
- id: count
  do: cli.run
  with: { command: user-count }
  expect:
    equal: { $.exit_code: 0, $.stdout_json.count: 1 }
```

- `program` is a name looked up on `PATH`, a name the binding's `programs` lists, which runs the file that entry's `path` gives instead of one on `PATH` (feature `cli.binding_programs`), so the trusted job hands the cli driver the program it built without putting its folder on `PATH` ([A cli suite](../../guides/ci-github.md#a-cli-suite)), an absolute path, a path from the repository root, or a path in [the instance's folder](../../guides/environments.md#instance-names-and-folders), `${instance.dir}/bin/app`, which Proctor fills in before the driver starts and which may stand only at its start (exit 3, ENV-01; feature `cli.program_instance_dir`); `args` are fixed, and a step adds at most `extra_args` more (0 by default), after them. `cli.run` takes `command`, `args`, `env` (below) and `stdin` (text, at most 1 MiB), and its kind is the command's `kind`, so one driver both acts and observes. An undeclared command, too many arguments, and `${secret...}` in `args`, `env` or `stdin` are refused (exit 3, CLI-03), and `${fill(N)}` anywhere in a cli step's `with` (exit 3, HTTP-02). A step's argument or `env` value can hold a tab, a line feed or a carriage return, so a step can pass a real multi-line argument, which the program gets as written (feature `cli.args_line_breaks`); a NUL, which no argument can hold, and every other control character are refused (exit 3, CLI-03). A value a reference fills in when the step runs, such as a saved one, is passed as it is, except that one holding a NUL makes the step ERROR `invalid_request`. The request excerpt quotes each argument and value with these characters escaped (`"a\tb\nc"`), as the terminal, the report's JSON and transcripts do with every value they show, so a value can't start a line of its own in any of them.
- An `act` command needs `targets` and a later state check like any act (EXE-07), through a cli `observe` command with one of those `targets` or a relation; an observe command without `targets` reports `command/<name>`. `destructive: true` puts an act under EXE-09, its target being each target with the step's arguments. Every step expects `$.exit_code` in `equal` (CLI-05), and an observe step a claim that a run printing nothing and exiting at once would fail, such as `contains` on `$.stdout_text`, any claim on a field of `$.stdout_json` or `$.stdout_jsonl`, or `$.timed_out: true` (EXE-03): claims on `$.exit_code`, `$.cpu_user_ms`, `$.cpu_system_ms` and `$.max_rss_kib`, and claims such a run meets, such as `$.timed_out: false`, `$.killed: false`, `at_most` on `$.duration_ms`, an `equal` of an empty text, `absent`, `excludes` or `none`, show nothing about what the command read, so they don't count. A checker that prints nothing when it passes, such as `go vet`, a linter or a formatter's check, can't meet this with `equal: { $.exit_code: 0, $.stdout_text: "" }`, since a program that never looked at anything passes it too: declare a script under `proctor/` that runs the checker and prints what it checked, such as `vet: 12 packages, 0 findings`, and claim that line with `equal` or `contains`. Every declared command must be used by a step (CLI-01).
- The program runs directly, never through a shell, in its `dir`: the repository root without one, a folder below it, the instance's own folder `${instance.dir}` or a folder below it (`dir: ${instance.dir}/work`), or another absolute path (feature `cli.dir_outside_repository`). Proctor fills in `${instance.dir}`, which may stand only at the start of `dir` (exit 3, ENV-01), with the folder [the instance](../../guides/environments.md#instance-names-and-folders) has in that run. A `dir` in the repository must be reached without a symbolic link inside it and be there when the driver starts (exit 3, CLI-01); one outside it, such as a folder an earlier step makes, must be a folder when the command runs, or the step is ERROR `invalid_request`. `dir` only chooses where the program starts: the program and the files CLI-04 checks are still found as below.
- The program gets only `PATH`, `HOME`, `TMPDIR` and the variables its command gives, at most 64, each from one of three places, which the policy, and so review of `proctor.yaml`, decides:
  - `env: [<NAME>, ...]`: each value comes from the binding, once: as `<NAME>_env: <VARIABLE>` (`DATABASE_URL_env: APP_DATABASE_URL`) for a secret, read from that environment variable and scrubbed from the report, or as plain text in `values: { <NAME>: <value> }` (`values: { WORK_DIR: /tmp/work }`) for a value that isn't secret, such as a path, which the report shows as it is. A listed variable without a value, one given both ways, and one no command lists are refused by `run` and `validate --reuse-instance` (exit 3, CLI-02).
  - `fixed_env: { <NAME>: <value> }`: a value written in the policy, such as `CI: "1"` or `HOME: ${instance.dir}/home`, for what is the same on every run and needs no wrapper script to export (feature `cli.fixed_env`). It may set `PATH`, `HOME` and `TMPDIR` in place of Proctor's own (the driver still looks the program up on its own `PATH`; with [`proctor-sandbox`](#proctor-sandbox) as the `wrapper`, the program gets the sandbox's `HOME` and `TMPDIR` instead), and hold `${instance.dir}`, `${instance.name}` and `${instance.index}`.
  - `step_env: [<NAME>, ...]`: the variables a step may set itself, as `with: { command: build, env: { CI: "${row.switch}" } }`, such as one value per table row (feature `cli.step_env`); a variable the step leaves out isn't set. A step's `env` naming a variable its command's `step_env` doesn't list is refused (exit 3, CLI-03), so the policy stays the list of what a specification can change. `step_env` can't list `PATH`, `HOME`, `TMPDIR` or a variable starting with `LD_` or `DYLD_`, which choose the programs and libraries that run (exit 3, CLI-01): give those a fixed value in `fixed_env`. The step's request excerpt ends with the variables it set, `with CI="1"`, and a transcript holds them in the step's `with`.

  A variable listed in two of the three, or twice, isn't a variable name, or holds a NUL or a control character other than tab, line feed and carriage return in `fixed_env`, is refused (exit 3, CLI-01).
- A policy declares at most 500 commands (exit 3, CLI-01, feature `cli.max_commands_500`), and from 450 on `validate` says how many are left in a [note](../cli.md#what-validate-notes). A larger suite declares the rest under a second driver with `official: cli`, such as `tools`, whose steps are `tools.run`; a read on one of the two counts as the state check of an act on the other only through a [relation](../specifications.md#state-checks-across-drivers).
- The policy's `defaults: { fixed_env, env, dir, timeout, grace }` gives every command those keys unless it gives its own, so a suite sets `HOME` and its application's home folder once (feature `cli.policy_defaults`):

  ```yaml
  policy:
    defaults:
      fixed_env: { HOME: "${instance.dir}/home", APP_HOME: "${instance.dir}/app" }
      env: [APP_TOKEN]
      timeout: 30s
    commands:
      status: { program: bin/app, args: [status], kind: observe }
      migrate: { program: bin/app, args: [migrate], kind: act, targets: [schema], timeout: 2m }
  ```

  `fixed_env` joins the defaults' variables with the command's, and a command's own value for a variable replaces the default's; `env` joins the two lists, so a command can't drop a default variable, and listing one again is refused; a command's own `dir`, `timeout` and `grace` replace the defaults'. A variable in one family in `defaults` and another in a command, such as a default `fixed_env` `HOME` and a command's `env` or `step_env` `HOME`, is refused, naming both places (exit 3, CLI-01). Each command is checked with what it gets from both, and a message names where each value came from, such as `grace 5s (defaults.grace) is more than half of timeout 6s (commands.build.timeout)`; a bad value in `defaults` is refused once, at `defaults`. An empty `defaults` is refused (exit 3, CLI-01), and so is one with any other key, such as `step_env` or `program` (exit 3). `${instance.dir}` works in `defaults`' `dir` and `fixed_env` as it does in a command's. A step summary and TIME-13 name `defaults.timeout` when a command's timeout comes from it. `proctor diff` lists a change under `defaults` once, under `driver_policy_changed`, naming the commands it reaches and those that set their own value, a longer `defaults.timeout` as one `driver_timeout_longer` naming the commands that inherit it, and an added command with the keys it takes from `defaults` ([`proctor diff` kinds](../diff.md#proctor-diff-kinds)).
- Proctor gives the driver the repository: the checkout for `run` and authoritative `run`, and the mutant's copy for `mutate`, so an act runs the mutated build. A binding that sets `drivers.<name>.repository` or `drivers.<name>.programs` exits 3: Proctor sets `programs` from the binding's own `programs`.
- An `observe` program must be outside the repository, or under the protected root or a `protected_paths` folder, reached without a symbolic link inside the repository, and so must every repository file or folder a fixed or step argument names, so a pull request can't change what the check reports (CLI-04). The driver takes an argument as an absolute path or a path from the command's `dir` (the repository root without one), and checks it when a regular file or a folder is there. A folder counts as a file does, since a program can run what it holds, as `python3 chk` runs `chk/__main__.py`: it must be the protected root, a `protected_paths` folder or a folder inside one, or outside the repository, and a folder that holds the repository, such as `/` or the checkout's parent, is refused too (feature `cli.observe_folders`). An argument starting with `-` is a flag and names no file, unless it is `-x=value` or `--name=value`, whose value after the first `=` is checked like any other argument. When the program reads its arguments as something else, such as names in a folder of its own, `file_args` lists the positions of the ones that do name repository files, counting from 1 through `args` and then the step's arguments, and only those are checked; `file_args: []` checks none, which review of `proctor.yaml` then vouches for, and a position past `args` and `extra_args`, or a repeated one, is refused (exit 3, CLI-01). A step's `env` value on an observe command is checked the same way, so a step can't give a variable the path of a file a pull request controls. CLI-04 covers only files in the repository: what the program reads elsewhere, such as a work folder an act filled, is what the check is about, so the driver doesn't check it. An `act` program may be the application's own build output, and an `act` command is never checked for CLI-04.
- A runner, a program that reads a project file from its working folder rather than from its arguments, such as `make` reading the `Makefile`, can run an `observe` command only where a pull request can't change that file either (CLI-04, feature `cli.observe_runners`). The driver knows a runner by its program's file name, wherever the program is, and looks from the command's working folder (its `dir`, the repository root without one), as the runner does:
  - `make` and `gmake` read `Makefile`, `makefile` or `GNUmakefile`, and `mvn` and `mvnw` read `pom.xml`, from the working folder itself, so it must be in the protected tree, unless an argument names the file (`-f`, `--file`, and for `make` `--makefile`), which is then checked like any argument file. In a runner's one-letter options, the file or folder may follow in the same argument, as in `-fscripts/build.mk` or `-Cscripts`, and is checked too; Maven's `-fae`, `-ff` and `-fn` name no file.
  - `python`, `python3`, `pypy3` and the other `python<version>` and `pypy<version>` import modules from the working folder when given `-m`, `-c`, `-` or no script, so it must be in the protected tree, unless `-I` or `-P` comes first or `fixed_env` sets `PYTHONSAFEPATH`. A script or folder argument is checked as above.
  - These read the nearest of their files, looking from the working folder up, which must be in the protected tree, so the search can't reach the unprotected tree first: `just` (`justfile`, `Justfile` or `.justfile`, unless `-f` or `--justfile` names one), `rake` (`Rakefile`, `rakefile`, `Rakefile.rb` or `rakefile.rb`, unless `-f` or `--rakefile` names one), `npm`, `npx`, `pnpm`, `pnpx`, `yarn`, `yarnpkg`, `bun` and `bunx` (`package.json`), `deno` (`deno.json`, `deno.jsonc` or `package.json`), `go` (`go.mod`), `cargo` (`Cargo.toml`), `gradle` and `gradlew` (`settings.gradle` or `settings.gradle.kts`), `bundle` (`Gemfile` or `gems.rb`), and `poetry` and `uv` (`pyproject.toml`).
  - Some also read files from every folder above the working folder, so none of these may be in an unprotected folder on the way up to the repository root: for the `npm` family `package.json`, `.npmrc`, `.yarnrc`, `.yarnrc.yml`, `pnpm-workspace.yaml` and `bunfig.toml`; for `deno` its three files; for `go` `go.work`, unless `fixed_env` sets `GOWORK: "off"`; for `cargo` `Cargo.toml`, `.cargo/config.toml`, `.cargo/config`, `rust-toolchain` and `rust-toolchain.toml`; for `mvn` `.mvn`; and for `uv` `pyproject.toml` and `uv.toml`.

  So a `make` check runs with `dir: proctor/checks` and its `Makefile` there, and a `go run` check in a module of its own, `proctor/checks/go.mod`. Where the application's own project file sits at the repository root and the runner reads it from every folder, such as `npm` with the root `package.json`, run the script directly instead (`node proctor/checks/count.js`). The driver checks a runner whenever it checks argument files: when it starts, at `validate --reuse-instance`, and before every call, where a refusal makes the step ERROR `invalid_request`. It doesn't recognize a runner it doesn't list or one started through another program (`env make`, `sh -c 'make count'`), which review of `proctor.yaml` vouches for, as for `file_args`.
- `validate` refuses (exit 3) an `observe` program in the unprotected tree (CLI-04), a program under the protected root that isn't in the repository (CLI-01), and one under it or a `protected_paths` folder that isn't a regular, executable file (CLI-01), read from the commit with `--commit`. A program on `PATH` or at an absolute path, and the files arguments name, depend on the machine and the working tree, so `validate --reuse-instance` checks them as `run` does before sending anything: it starts the driver with the binding and the repository, which refuses a program that isn't there or isn't executable (CLI-01), a missing `<NAME>_env` (CLI-02), and a program, fixed argument or step argument without `${...}` that names a file or folder a pull request can change, or a runner whose project file a pull request can change (CLI-04). The driver checks again before every call, where a step argument that names such a file once its references are filled in makes the step ERROR `invalid_request`.
- A command's `timeout` (at most 10m) is the deadline of each step that runs it without a `timeout` of its own, in place of the default call timeout, so a slow command needs it set only once. A step's own `timeout` still wins, but can't be longer than its command's (exit 3, TIME-13), since the driver stops the command at its `timeout` anyway; and a command `timeout` longer than `time_limits.max_call` is refused for each step that would wait for it (exit 3, TIME-13). Each command runs in its own process group, and its deadline is the longest it runs: the group gets SIGTERM the command's `grace` before the deadline (default 2s; 0s to 1m and at most half its `timeout`; never more than half the deadline), then SIGCONT, so a stopped process acts on the SIGTERM too, and the command can clean up, and SIGKILL at the deadline if anything in it still runs; `grace: 0s` skips the SIGTERM. The group is killed again when the command exits, so nothing it started outlives the step, and a keeper process, in a session of its own, kills it when the driver ends first, such as when the run is interrupted (feature `cli.run_keeper`). The fact holds everything the program wrote before it exited, however slow the machine or, in a container, Docker is to deliver it (feature `cli.program_end`); what a child still running then writes later isn't in it, on this machine and in a container alike, and when such a child left the process group, as `setsid` does, and still holds the output 200 ms later, the step's summary says so. A step with a short `timeout` can check a command's interrupt handling: `timed_out: true` with `killed: false` means everything in the group ended within the grace. A stopped command's step summary names the limit that stopped it, the step's deadline or the command's `timeout`, with its value, the grace and the key that raises it, and whether it ended within the grace or was killed. The fact is `command`, `exit_code` (-1 when a signal ended it), `signal` when a signal ended it, such as `TERM`, `KILL` or `PIPE`, and then the step's summary says `was ended by SIG<name>` rather than `exited` (with a `wrapper`, the wrapper's; [in a container](#commands-in-a-container) there is none, since Docker's API reports only an exit code), `duration_ms`, `timed_out` (stopped at its deadline), `killed` (still running at the deadline, so SIGKILL stopped it), `stdout_text`, `stdout_json` when stdout is one JSON value, `stderr_text`, `stdout_truncated` and `stderr_truncated`, and `overflow` with `overflow_reason` when a stream passes 1 MiB, of which the first 1 MiB is kept; a claim on a cut text fails (HTTP-13). On Linux and macOS, when the driver runs the program itself, on this machine without a `wrapper`, the fact also has what the program used, as the system reports it when the program exits (feature `cli.resource_usage`): `cpu_user_ms` and `cpu_system_ms`, the CPU time in user and in system mode of the program and of the descendants it waited for, and `max_rss_kib`, the largest resident memory of any one of those processes, in KiB, not their sum; a descendant still running when the program exits isn't counted. Through a `wrapper` the driver waits on the wrapper, so the numbers would describe it, such as `proctor-sandbox`'s `docker` client, and in the binding's `container` it waits on Docker's API: there the fact has none of them, and a claim or a `save` on one is refused (exit 3, CLI-05) by `run` and `validate --reuse-instance`, which know the binding. JSON writes `<`, `>`, `&` and control characters in six bytes each, so when `stdout_text`, `stdout_json` and `stderr_text` together would make the answer larger than the driver protocol's 16 MiB message, stdout is kept as it is and `stderr_text` is cut sooner, with `stderr_truncated`, `overflow` and a reason that says so; an answer always fits. `duration_ms` runs from the program's start to its exit as the driver sees them, so when the program runs through a wrapper, such as the binding's `wrapper` starting a container (about a second each), the wrapper's own time counts too, and Proctor can't tell the two apart: keep a timing claim on it loose enough for the slowest environment it runs in, or have the command measure the work itself and print the time on stdout. For approved transcripts, scrub `$.duration_ms`, and `$.cpu_user_ms`, `$.cpu_system_ms` and `$.max_rss_kib` where the fact has them, since each run gives its own.
- `network: none` on a command runs it without network, enforced by the operating system, so a command that is meant to work offline fails where it reaches out, such as a tool that quietly looks something up on the internet, instead of passing on a machine that happens to be online. No IP connection, listener or datagram gets through, loopback included, so neither a local service nor a host name works: on macOS the program runs under `/usr/bin/sandbox-exec` with a profile that denies IP and the name service's socket, and on Linux in a new network namespace whose only interface is a loopback that is down, inside a new user namespace that maps only Proctor's user and group (as root, in a network namespace alone). Everything the program starts stays inside. Unix sockets at a path stay open, so a program that asks another process to connect for it, such as `docker` through Docker's socket, or on Linux a name lookup a local service such as `nscd` answers through one, isn't stopped. A setuid program gains no privileges on Linux, and a file another user owns shows as owned by `nobody`. Before the first scenario, with the repository known (`run`, `validate --reuse-instance`), the driver starts a probe the same way and checks that it can't connect to a listener the driver opened on 127.0.0.1; when the probe can't be started or gets through, such as where unprivileged user namespaces are turned off (Ubuntu's AppArmor does by default; `sysctl kernel.apparmor_restrict_unprivileged_userns=0` allows them), in a container without the seccomp profile or capabilities to create them, or on a system other than Linux and macOS, it refuses to run, naming the commands (exit 3, CLI-06); nothing lets such a command run with the network instead. The step's request excerpt ends `without network`. To see which hosts a command tries to reach, run it with network through a [simulator started with `--proxy`](fakes.md#http-simulator) instead. Removing `network: none` is a weakening in `proctor diff` (`network_allowed`).
- The binding's `wrapper: [<absolute path>, <args>...]` runs every command of the driver through a program the job chooses, such as a script that starts a container without network: the driver starts the wrapper with its arguments, then the command's program as the path it resolved and checked, then the command's arguments, so `wrapper: [/opt/sandbox/run, --]` runs `user-count` as `/opt/sandbox/run -- /repo/proctor/checks/user-count.sh`. The program, `dir`, `env`, the checks before every run (CLI-01, CLI-04), `timeout` and `grace` stay as they are: the wrapper starts in the command's folder, with exactly the command's environment, which it must pass on itself, such as `docker run --env NAME`, and as the leader of the process group the deadline stops, so a wrapper that hands the command to a daemon, such as `docker run`, must pass SIGTERM on (`docker run` does) and stop what it started itself, since SIGKILL at the deadline reaches only the processes in the group. `network: none` cuts the wrapper's network too; a wrapper that starts a container through Docker's socket still works, and then the container's network is the wrapper's to cut (`docker run --network none`). The wrapper must be a clean absolute path to an executable regular file, not looked up on `PATH`, with at most 64 arguments, and outside the repository's unprotected tree, since observe commands run through it too (exit 3, CLI-02 and CLI-04); in authoritative mode it, or a `container`, must be given (MODE-06), and it must be outside the checkout altogether (MODE-01). The driver hashes it when it starts and before every run, and a wrapper whose SHA-256 changed makes the step ERROR `invalid_request` (CLI-02). [`proctor-sandbox`](#proctor-sandbox), shipped with `proctor`, is a wrapper that runs each command in a fresh, locked-down container, and the only wrapper whose isolation the driver proves. To run the commands in a container that is already running, such as the application's, give the binding `container` instead ([Commands in a container](#commands-in-a-container)); `wrapper` and `container` can't both be given (exit 3, CLI-02).
- The report has `proof observe_files: proven`: each `observe` command's program file, each file or folder its arguments or a step's `env` values name, and each project file a runner reads, is where the tested commit can't change it, as above. It doesn't prove what the program reads or runs beyond those files: the code `sh -c` is given is fixed text, but a file that text names, a runner started through another program, a module a protected script loads from elsewhere, such as `node_modules`, or a program a protected script starts, such as the repository's own build, can change with the commit. With a wrapper, `proof wrapper: proven` names it, its arguments and its SHA-256. With a `network: none` command, `proof network_none: proven` names those commands and how their network is cut. The report also has `sandbox: unproven`: a command runs as Proctor's user, with that user's files, and with its network unless it has `network: none`; through a wrapper, the driver can't tell what the wrapper takes away, unless the wrapper is `proctor-sandbox`, and then `sandbox: proven` says what its container takes away ([The sandbox proof](#the-sandbox-proof)). In authoritative mode the job isolates the commands with a wrapper or a container; see [A cli suite](../../guides/ci-github.md#a-cli-suite). [Commands in a container](#commands-in-a-container) says what the proofs cover there.
- `proctor diff` compares a command as the policy writes it, its `program`, `args` and other keys, and lists a changed protected file, but it can't tell what a program or script runs. A changed `sh -c` text is a `driver_policy_changed` path like any other argument, whatever the new text does; a command that runs `exec "$@"` runs whatever a step passes it, so the step's `with` decides; and a script that calls `pkill -f`, a build or another program does what those do today, which no protected file records. None of these is a weakening `proctor diff` can list, so keep what a check runs in a script under the protected paths rather than in an argument, and read the scripts a command reaches when you review a change to them.

- `cli.run` (`command`, `args` up to the command's `extra_args`, `env` for the command's `step_env`, `stdin` up to 1 MiB, `close_stdout` and `close_stderr`; kind from the command; fact `command`, `exit_code`, `signal`, `duration_ms`, `timed_out`, `killed`, `stdout_text`, `stdout_json`, `stdout_jsonl`, `stdout_jsonl_tail`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow`, `overflow_reason`, `cpu_user_ms`, `cpu_system_ms`, `max_rss_kib`). `cli.start` (`as`; `with` as `cli.run` and `close_stdin`, on a command with `start: true`; act; fact `command`, `pid`, `started`), `cli.output` (`on`; observe, accumulates; fact `command`, `exited`, `exit_code`, `signal`, `duration_ms`, `timed_out`, `killed`, `stdout_text`, `stdout_json`, `stdout_jsonl`, `stdout_jsonl_tail`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow`, `overflow_reason`, `cpu_user_ms`, `cpu_system_ms`, `max_rss_kib`), `cli.signal` (`on`; `signal`: TERM, INT, HUP, QUIT, KILL, USR1, USR2, TSTP, STOP or CONT; `to`: `group`, the default, or `program`; `when: { output }`; act; fact `command`, `signal`, `running`, `delay_ms`) and `cli.stdin` (`on`; `text` up to 1 MiB, `close`, and on a terminal `keys` and `paste`; act; fact `command`, `bytes`, `closed`), at most 16 processes open at once; see [Processes](#processes). On a command with `terminal: true`, `cli.start` also takes `cols`, `rows` and `background`, and `cli.screen` (`on`; observe, accumulates; the screen, with `overflow` and `overflow_reason`) and `cli.resize` (`on`; `cols`, `rows`; act) work on it; see [Terminal programs](#terminal-programs). On a command with `rpc: lines`, `cli.start` also takes `answers`, and `cli.rpc` (`on`; `method`, `params` and `notify`, or `reply_to` and `result` or `error`; act; fact `command`, `id`, `method`, `reply_to`, `result`, `error`, `messages`, `exited`, `overflow`, `overflow_reason`) and `cli.messages` (`on`; `after`, `where`; observe, accumulates; fact `command`, `count`, `entries`, `last_seq`, `overflow`, `overflow_reason`, `exited`, `exit_code`, `signal`, `stderr_text`, `stderr_truncated`) work on it; see [JSON-RPC programs](#json-rpc-programs). Policy `commands: { <name>: { program, args, kind, targets, destructive, extra_args (0 to 64), dir, env, fixed_env, step_env, timeout (at most 10m), grace (0s to 1m, default 2s; at most 5s with start), file_args, network (none), start, terminal, rpc (lines) } }`, at most 200 commands, and `defaults: { fixed_env, env, dir, timeout, grace }`; binding `<NAME>_env` or `values.<NAME>` for each variable a command lists, `wrapper` or `container`, and `repository`, which Proctor sets. Output is cut at 1 MiB per stream; process groups and SIGTERM are Unix only, elsewhere only the program is killed, at the deadline. See [CLI checks](#cli-checks).

### Processes

`start: true` on an `act` command lets a step start it and work with it while it runs, such as a daemon, a server or a program that waits for input: `cli.start` opens a handle the step names with `as`, and later steps of the scenario read its output, signal it and write to its stdin with `on` (feature `cli.processes`). A daemon that prints a banner, refuses a second copy of itself and shuts down cleanly on SIGTERM:

```yaml
        serve:
          program: bin/server
          args: [--foreground]
          kind: act
          targets: [server]
          extra_args: 1
          grace: 3s
          start: true
```

```yaml
- id: start
  do: cli.start
  as: server
  with: { command: serve, args: ["--name=${run.id}"] }
  expect:
    equal: { $.started: true }
- id: ready
  do: cli.output
  on: server
  eventually: { within: 10s, every: 200ms }
  expect:
    contains: { $.stdout_text: listening }
- id: second
  do: cli.start
  as: second
  with: { command: serve, args: ["--name=${run.id}"] }
  expect:
    equal: { $.started: true }
- id: refused
  do: cli.output
  on: second
  eventually: { within: 10s, every: 200ms }
  expect:
    equal: { $.exited: true, $.exit_code: 1 }
    contains: { $.stderr_text: already running }
- id: stop
  do: cli.signal
  on: server
  with: { signal: TERM }
  expect:
    equal: { $.running: true }
- id: stopped
  do: cli.output
  on: server
  eventually: { within: 10s, every: 200ms }
  expect:
    equal: { $.exited: true, $.exit_code: 0 }
    contains: { $.stdout_text: shut down }
```

- `cli.start` takes what `cli.run` takes and goes through the same checks before the program starts, CLI-01 to CLI-06 included: its `dir`, `env`, `fixed_env` and `step_env`, the binding's `wrapper` or `container`, and `network: none`. With `close_stdin: true` it closes the program's stdin once `stdin` is written, so a program that reads to the end of its input, such as one that reads a request on stdin, gets it without a `cli.stdin` step (feature `cli.start_close_stdin`); `cli.run` always closes stdin, and refuses `close_stdin` (exit 3). It returns once the program has started, with fact `command`, `pid` and `started`; a program that can't start makes the step ERROR `invalid_request`. One that Docker hasn't started in the binding's `container` by the step's deadline, or within 30 s, makes it ERROR `timeout`, for `cli.run` too: when Docker starts it after all, the driver kills it at once, but not when the driver has ended by then, so look for it in the container when Docker was that slow. A command without `start: true` is refused (exit 3, CLI-07), and so is `start: true` on an `observe` command, since a process that runs on after its step changes what later steps see. A `start: true` that no `cli.start` uses is refused like an unused command (exit 3, CLI-07).
- `close_stdout: true` and `close_stderr: true`, on `cli.run` or `cli.start`, start the program with that stream's reader already gone, as in `program | head -c 0`, so its first write there gets a broken pipe: SIGPIPE ends it, which `cli.run` and `cli.output` report as `signal: PIPE` with `exit_code: -1`, or, if it ignores SIGPIPE, the write fails with `EPIPE` and it goes on, its exit code and its other stream reported as usual; the closed stream reads as empty (feature `cli.close_output`). They need pipes the driver opens on Linux or macOS: a command with `terminal: true`, `close_stdout` on one with `rpc`, and either on a system other than Linux and macOS, are refused (exit 3, CLI-07), and either in a binding with `container`, whose engine reads the program's output, is ERROR `invalid_request` (CLI-07). With a `wrapper`, the wrapper's stream is the one closed, so the program sees it only if the wrapper passes its own stdout and stderr on, as one that `exec`s the program does.
- `cli.start`, `cli.signal` and `cli.stdin` act, and need a later state check (EXE-07): a step on the handle takes its command's `targets`, so a `cli.output` on it counts, and so does a cli `observe` command with one of those targets. Since the program starts at `cli.start`, in the state earlier acts left, a `cli.output` on it also counts for an act before the start, on a related target or through a relation ([State checks across drivers](../specifications.md#state-checks-across-drivers), feature `exe07.started_handle`). A program that prints only what arrives after it starts, such as `tail -n0 -f`, can't show such an act: an expectation that only claims absence on its output proves nothing about it, so expect what the act made appear, or check the act with another read. `destructive: true` puts `cli.start` under EXE-09 as it does `cli.run`. FIX-05 treats the output like any other read: a literal sent in `args`, `stdin` or a `cli.stdin` `text` and expected later needs `${run.id}` or a waiver, since a program can print what an earlier run left. In a table, a handle is refused in `setup` and `teardown` and in a table whose rows are one step (HND-08), and a multi-step row's handles close when the row ends.
- `cli.output` reads what the process has written so far and observes, so sample it with `eventually`: its fact is `command`, `exited`, `exit_code` and `signal` once the program has exited (`exit_code` -1 and `signal`, such as `TERM` or `KILL`, when a signal ended it), `duration_ms` since the start, `timed_out` and `killed` as for `cli.run`, `stdout_text`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow` with `overflow_reason`, and `stdout_json` once the program has exited and stdout, closed, holds one JSON value, and `cpu_user_ms`, `cpu_system_ms` and `max_rss_kib` once it has exited, where `cli.run` has them. `stdout_jsonl` and `stdout_jsonl_tail` are there while it runs too, as for `cli.run`, so `eventually` can wait for a record: a line still being written is the tail until its newline arrives. Each stream keeps its first 1 MiB and counts the rest, as `cli.run` does, and a text that ends inside a character ends before it until the rest arrives. What it reports only grows, so `eventually` needs an expectation that holds only once something arrived (TIME-14): pair `$.exit_code: 0` with `$.exited: true`. A fact with `exited: true` holds everything the program wrote (feature `cli.program_end`); what a child it left running writes later still arrives in later reads. With a wrapper, `pid`, `exited` and `exit_code` are the wrapper's; [in a container](#commands-in-a-container), `pid` is the program's in the container.
- `cli.signal` sends `TERM`, `INT`, `HUP`, `QUIT`, `KILL`, `USR1`, `USR2`, `TSTP`, `STOP` or `CONT` to the process group, as Ctrl-C in a terminal sends SIGINT to everything a command started, or with `to: program` to the program alone, so what it started in its group doesn't get it (features `cli.signal_stop` and `cli.signal_to`); its fact is `command`, `signal` and `running`, false when the program had already exited, so only what it left running in the group got the signal, and with `to: program` nothing is sent. `STOP` stops the group whatever it does, `TSTP` as Ctrl-Z does, so a program can catch it, and `CONT` resumes it; a stopped program shows as `T` in `ps`, and stays stopped until `CONT`, though SIGKILL still ends it, and the deadline's and the close's SIGTERM are followed by SIGCONT, so it acts on them. A group whose program's parent isn't in its session, such as a program on a terminal ([Terminal programs](#terminal-programs)), is orphaned, and the system drops a `TSTP` that such a group doesn't catch, so use `STOP` to stop it. With a wrapper, the wrapper's group or, with `to: program`, the wrapper gets the signal, so a wrapper that hands the command to a daemon must pass the signal on, as `docker run` does; since no program can catch SIGSTOP to pass it on, `STOP` and `CONT` through a wrapper are refused, and through [`proctor-sandbox`](#proctor-sandbox), whose container's init passes a signal on to the program alone, the default `to: group` is refused, so give `to: program` (CLI-07: exit 3 at `run` and `validate --reuse-instance`, which know the binding, and ERROR `invalid_request` at the step). [In a container](#commands-in-a-container), `to: program` signals the program's process in the container.
- `when: { output: <pattern> }` makes `cli.signal` wait until the program's stdout, or on a terminal its screen's `text`, matches the pattern, then send the signal at once, so a step signals a program while it is at a point it prints, such as a prompt it waits at (feature `cli.signal_when_output`). The pattern is RE2, found anywhere in the text unless anchored, at most 1 KiB, without `${...}`, and mustn't match an empty text, which would match before the program wrote anything (exit 3, CLI-07). The fact then has `delay_ms`, the time from when the output that completed the match reached the driver to when the signal was sent, Docker's API included in a container; on a terminal it counts from the program's last write before the driver saw the screen match, so for a screen that already matched when the step began, the match may be older than that. The step's `timeout` bounds the wait: no match by then is ERROR `timeout`, and the program exiting first, or writing past the 1 MiB of stdout the driver keeps without a match, is ERROR `query_error`; neither sends anything.

  ```yaml
  # ... a step that started the program with as: agent
  - id: interrupt
    do: cli.signal
    on: agent
    timeout: 20s
    with: { signal: INT, when: { output: 'Run this command\? \[y/N\]' } }
    expect:
      equal: { $.running: true }
      at_most: { $.delay_ms: 1000 }
  ```

  Nothing else triggers a signal, such as a file appearing or a fake's request. To signal a program while a [fake](fakes.md) handles its Nth request, give that request's answer `delay: 10m` in an [answer sequence](fakes.md#answer-sequences), so the fake holds it after recording it, wait with `eventually` until the fake's `received` gives `$.count: N`, then send the signal.
- `cli.stdin` writes `text` (at most 1 MiB, without a NUL) to the program's stdin and, with `close: true`, closes it, so the program reads the end of its input; its fact is `command`, `bytes` and `closed`. Stdin stays open until then, unless the start had `close_stdin: true`: `cli.start`'s `stdin` is written to it at the start. A write the program doesn't read before the step's deadline makes the step ERROR `timeout`, and the rest is written as the program reads; a write while that one waits, or after stdin was closed, is ERROR `invalid_request` (CLI-07), and one to a program that closed its stdin or exited is ERROR `query_error`.
- Without `terminal: true`, the program's stdin, stdout and stderr are pipes, never a terminal, and it has no controlling terminal: drivers run in a session of their own, so a program that opens `/dev/tty` gets an error, as it does in CI, also when `proctor run` was started from a terminal (feature `drivers.own_session`). A program that asks only on a terminal, such as an approval prompt that a pipe skips or refuses, or a terminal UI, runs on one with `terminal: true` ([Terminal programs](#terminal-programs)).
- A process runs until its scenario ends: after the cleanup and teardown steps, which can still use it, its handle closes, and the driver sends its process group SIGTERM, then SIGCONT, so a stopped program acts on it, waits up to the command's `grace` for the program to exit (default 2s; at most 5s with `start: true`, since Proctor waits at most 11 s for a close, exit 3, CLI-07), then kills the group with SIGKILL and waits for the program; `grace: 0s` kills it at once. The driver answers the close within 10 s, so Proctor, which waits 11 s, never has to stop it: a close that hasn't finished by then is reported `failed`, saying what it was doing, such as sending SIGTERM to the group in a container, and for how long, and the driver goes on stopping the group; a SIGTERM or SIGKILL that fails, such as one Docker didn't answer within 10 s, is reported `failed` too, unless the container has stopped or is gone, so nothing in it can still run (CLI-07). A command's `timeout` is the longest it runs, as for `cli.run`: SIGTERM its `grace` before, SIGKILL at it, and `timed_out` and `killed` in the fact. Each group also has a keeper, a copy of the driver that only waits, `proctor-driver-cli -process-keeper` in `ps`, in a process group of its own, so no signal a step sends the program's group reaches it: when the driver ends without closing the handle, however it ends, such as when Proctor stops it after a call timed out or Proctor itself is killed, the keeper kills the group. So nothing in the group outlives the scenario, a failed step or a stopped driver. A process that leaves its group, as `setsid` and daemons that detach themselves do, isn't stopped, so run a daemon in the foreground; when such a process still holds the output open after the group was killed, the handle's close is reported `failed`, saying so, and a passing scenario becomes ERROR `handle_close_failed` (CLI-07, [Handles](../driver-protocol.md#handles)).
- A scenario has at most 16 processes open at once, and a 17th `cli.start` is ERROR `invalid_request` (CLI-07). Process groups are Unix only, so elsewhere `start: true` is refused (exit 3, CLI-07).
- The report lists each process under the scenario's `handles`, with its close result, and has `proof processes: proven`, naming the commands with `start: true` and saying how their groups are stopped, and that a process that left its group isn't, and for a command with `terminal: true`, that the program leads a session of its own on the terminal, whose first process group is the one stopped. `proctor diff` lists a command gaining `start: true` as a weakening (`start_allowed`), and in authoritative mode a change to it is a protected change like any to `proctor.yaml` (INT-23).

### Terminal programs

`terminal: true` on a command with `start: true` runs it on a pseudo-terminal the driver opens, and a terminal emulator in the driver keeps the screen the program draws, so a step checks what a person would see: the rows of text, the cursor, the alternate screen and the terminal's modes, and types keys into it (feature `cli.terminal`). A terminal UI that asks before it runs a command and quits on a second Ctrl-C:

```yaml
        ui:
          program: bin/app
          kind: act
          targets: [session]
          start: true
          terminal: true
```

```yaml
- id: start
  do: cli.start
  as: app
  with: { command: ui, cols: 100, rows: 30 }
  expect:
    equal: { $.started: true }
- id: ready
  do: cli.screen
  on: app
  eventually: { within: 20s, every: 100ms }
  expect:
    matches: { "$.lines[0]": '^app v\d+\.\d+\.\d+' }
    equal: { $.cursor.visible: true, $.modes.bracketed_paste: true }
- id: ask
  do: cli.stdin
  on: app
  with: { text: "Print ten lines for ${run.id}", keys: [Enter] }
  expect:
    equal: { $.closed: false }
- id: asked
  do: cli.screen
  on: app
  eventually: { within: 20s, every: 100ms }
  expect:
    contains: { $.text: ["Run this command?", "${run.id}"] }
- id: quit
  do: cli.stdin
  on: app
  with: { keys: [Ctrl+C, Ctrl+C] }
  expect:
    equal: { $.closed: false }
- id: closed
  do: cli.screen
  on: app
  eventually: { within: 10s, every: 100ms }
  expect:
    equal: { $.exited: true, $.alt_screen: false, $.cursor.visible: true, $.tty.echo: true }
```

- `cli.start` on the command takes `cols`, 2 to 500 (default 80), and `rows`, 2 to 200 (default 24), and `background`, a color written `#rrggbb`: the terminal answers a program's question for its background color (OSC 11) with it, so a program that picks a light or a dark theme from the answer can be checked with each, such as one table row per color; without `background` the question gets no answer, as in many terminals. The program leads a session of its own with the terminal as its controlling terminal, and its stdin, stdout and stderr are the terminal, so stderr shows on the screen. It gets `TERM=xterm-256color`, unless the command's `env` or `fixed_env` names `TERM` or the step's `env` sets it, even to an empty value, and no `COLORTERM`, so a program that picks its colors from `COLORTERM` draws a direct color as the nearest of the 256 palette colors unless the command sets `COLORTERM=truecolor`. The start refuses `stdin` and `close_stdin: true`, and `cli.run` refuses the command (exit 3, CLI-07): it is started, then typed into.
- `cli.stdin` on the handle types into the terminal: `text` as it is, `paste` as a paste, wrapped in `ESC[200~` and `ESC[201~` when the program has turned on bracketed paste (an end marker inside the text is dropped, as terminals do) and typed as it is when it hasn't, and `keys`, a list of at most 256 key names: `Enter`, `Tab`, `Shift+Tab`, `Backspace`, `Esc`, `Space`, `Up`, `Down`, `Left`, `Right`, `Home`, `End`, `Insert`, `Delete`, `PageUp`, `PageDown`, `F1` to `F12`, `Ctrl+A` to `Ctrl+Z`, `Ctrl+Space` (a NUL), `Alt+` and one printable ASCII character, and `Enter`, `Up`, `Down`, `Left`, `Right`, `Home` and `End` after one or more of `Ctrl+`, `Alt+` and `Shift+`, in that order, such as `Shift+Enter` or `Ctrl+Shift+Left` (feature `cli.terminal_keyboard_modes`). A step's paste goes first, then its text, then its keys. Keys are sent as xterm sends them, the arrow keys, `Home` and `End` as `ESC O` sequences once the program has turned on application cursor keys, and with a modifier as `ESC [ 1 ; <modifier> <letter>`, such as `ESC[1;5A` for `Ctrl+Up`. The terminal follows the keyboard modes a program turns on, as a modern terminal does: the kitty keyboard protocol's flags (`ESC[>Nu` pushes them, `ESC[<Nu` pops them, `ESC[=N;Mu` changes them, and `ESC[?u` asks for them, which the terminal answers), kept for the main and the alternate screen apart, and xterm's modifyOtherKeys (`ESC[>4;Nm`). With the kitty protocol's flag 1 on, `Esc`, `Ctrl+` and `Alt+` keys and a modified `Enter` or `Ctrl+Space` are sent as `ESC [ <code> ; <modifier> u`, such as `ESC[13;2u` for `Shift+Enter`, and `Alt+` takes only a letter or a digit, since the key that types a symbol depends on the keyboard's layout; with modifyOtherKeys at level 2 and the kitty flags off, they are sent as `ESC [ 27 ; <modifier> ; <code> ~`; without either, a modified `Enter` is the plain `Enter` a terminal sends (`ESC` and `Enter` with `Alt+`), and `Ctrl+Space` a NUL. Text and keys are refused (CLI-07) while the program has the kitty flags 8 or 16 on, or modifyOtherKeys above level 2, which send typed text as escape codes too. Ctrl-C reaches the program as a terminal sends it: as SIGINT to the terminal's foreground process group while the terminal's signal keys are on, and as the byte 3 when the program reads raw input. `close` is refused, since a terminal has no stdin to close: type `Ctrl+D` for an end of input. Validation refuses an unknown key name (exit 3, CLI-07).
- `cli.screen` reads the screen; it observes and, like `cli.output`, reads what has arrived on the handle, so it counts as the state check of an act on the handle and TIME-14 applies to it: an `eventually` that only says what mustn't be on the screen passes at the first sample, before the program drew anything, so also claim what must be there; a bound on `settled_ms` alone doesn't count, since it holds once time goes by, whether or not the program has answered (TIME-14). Its fact is `command`; `cols` and `rows`; `lines`, each row as text without trailing spaces, a wide character counted once; `text`, the rows joined with line feeds, without trailing empty rows; `spans`, the screen's text as runs of one style, row by row from the top, each `{ row, col, text, fg, bg, bold, italic, underline, reverse }`, where `col` counts cells from 0, a wide character's text standing in its first cell, and `fg` and `bg` are `#rrggbb` for a direct color (`ESC[38;2;r;g;bm`), a palette number 0 to 255 for the 16 basic and 256 palette colors, or `default`, and a row's trailing blank cells are left out unless their background, underline or reverse shows, so `any: { $.spans: { text: /compact, fg: "#a1b2c3" } }` claims that a word is drawn in a color (feature `cli.screen_spans`); `cursor`, `{ row, col, visible }`, counted from 0; `alt_screen`, whether the alternate screen is shown; `title`, the last title the program set (OSC 0 or 2); `bells`; `scrollback`, the rows that scrolled off the top of the main screen, oldest first, at most the last 1000, and `scrollback_dropped`, how many were dropped; `modes`, `{ application_cursor_keys, bracketed_paste, focus_reporting, mouse_tracking, synchronized_output }`; `settled_ms`, the time since the program last wrote anything, or a step last typed into the terminal or resized it, so `at_least: { $.settled_ms: 200 }` beside a claim on what the screen shows waits for the screen to stop changing once it shows it; `exited`, and once it has, `exit_code` and `signal` as `cli.output` gives them; `overflow` and `overflow_reason`: `lines` and `text` always fit in the answer, but on a large screen with many styles, or many combining marks, `spans` and `scrollback` could pass the 14 MiB the driver sends, so it keeps the first spans that fit, then the oldest scrollback rows that fit, and sets `overflow: true` with a reason that says how many of each were left out (feature `cli.screen_overflow`); then every claim on `$.spans` or `$.scrollback` but `any` and `present`, and on a negative index of either, fails, naming the reason, and the step's summary names it too; and `tty`, `{ echo, canonical }`, the terminal's line settings at that moment, which after the program exits show whether it gave the terminal back as it found it, such as echo turned on again after a hidden prompt. `tty` is there only on the host without a `wrapper`: with the binding's `container` Docker holds the terminal, and a wrapper, such as `proctor-sandbox`, whose `docker run -t` puts the terminal in raw mode while the program runs and restores it after, may hold it too, so the driver's terminal wouldn't show the program's settings.
- `cli.resize` (`cols` and `rows`, with the same limits) changes the terminal's size, which sends the program SIGWINCH; its fact is `command`, `cols` and `rows`. The screen keeps what still fits, and when it gets too few rows to hold the cursor's row, the top rows move into the scrollback, so the cursor stays on the screen, as xterm does. Through a wrapper or the binding's `container`, Docker passes the new size on to the container's terminal a moment after the step, so read the screen after it with `eventually`.
- The emulator handles cursor movement, erasing, inserting and deleting characters and lines, scroll regions, the alternate screen, line-drawing characters, wide characters and combining marks (at most 16 on one character; more are dropped), and answers the questions programs ask a terminal: its device attributes, the cursor's position, a mode's setting and the window's size. It keeps each cell's foreground and background colors, bold, italic, underline and reverse (SGR, in its `;` and `:` forms), fills what it erases, inserts or scrolls in with the current background, as xterm's `bce` does, and keeps no other text style, such as dim, blink or an underline's color; it records nothing of, and never acts on, hyperlinks, clipboard writes, notifications or images.
- `cli.output` on the handle gives the bytes the program wrote, escape sequences included, in `stdout_text`, and an empty `stderr_text`. A program that redraws only what changed, as most terminal interface libraries do, can write one piece of text across several writes with cursor movements between them, such as a word typed while it drew a frame, so a `contains` on typed text in `stdout_text` passes or fails with timing; read what the screen shows with `cli.screen`.
- `cli.signal` sends the signal to the program's process group, the first of the session it leads, or with `to: program` to the program. The group is orphaned, since the program's parent, the driver, is outside the session, so a `TSTP` the program doesn't catch is dropped: send `STOP` to stop it. A process the program moves to another group of that session, as a shell's job control does, doesn't get it; a key such as `Ctrl+C` reaches whichever group the terminal has in the foreground. When the handle closes, the driver stops the program's group as for any started command, and closing the terminal sends what is left of the session SIGHUP.
- With the binding's `container`, the program runs on a terminal Docker opens in the container, as `docker exec -t` does, of the size the start gives. With `proctor-sandbox` as the `wrapper`, the sandbox runs its container with `-t` when its stdin is a terminal, so the program gets one there too, and passes `TERM` on to it; another wrapper gets the terminal as its stdin, stdout and stderr, and must pass it on.
- `cli.screen`, `cli.resize`, and `keys` or `paste` in `cli.stdin`, on a process started without `terminal: true` are ERROR `invalid_request` (CLI-07), and so are `cols`, `rows` and `background` for such a command (exit 3 at validation). `terminal: true` needs `start: true`, and a pseudo-terminal, which the driver opens only on Linux and macOS (exit 3, CLI-07).

### JSON-RPC programs

`rpc: lines` on a command with `start: true` drives a program that speaks JSON-RPC 2.0 on its stdin and stdout, one message per line, such as an MCP server run over stdio or an editor protocol such as ACP: a step sends it requests and notifications and answers its own requests, and the driver reads every line it writes as a message (feature `cli.rpc`). An MCP server that lists its tools, asks the client for its roots, and reports progress before a tool's result:

```yaml
        mcp:
          program: bin/mcp-server
          kind: act
          targets: [notes]
          start: true
          rpc: lines
```

```yaml
- id: start
  do: cli.start
  as: server
  with:
    command: mcp
    answers:
      - { match: { method: roots/list }, result: { roots: [{ uri: "file:///work/${run.id}" }] } }
  expect:
    equal: { $.started: true }
- id: initialize
  do: cli.rpc
  on: server
  with:
    method: initialize
    params: { protocolVersion: "2025-06-18", capabilities: { roots: {} }, clientInfo: { name: proctor, version: "1" } }
  expect:
    equal: { $.result.protocolVersion: "2025-06-18" }
- id: initialized
  do: cli.rpc
  on: server
  with: { method: notifications/initialized, notify: true }
  expect:
    equal: { $.exited: false }
- id: add
  do: cli.rpc
  on: server
  with: { method: tools/call, params: { name: add_note, arguments: { text: "note ${run.id}" } } }
  expect:
    equal: { $.result.isError: false }
    any:
      $.messages: { method: notifications/progress }
- id: notes
  do: cli.messages
  on: server
  with: { where: { $.method: roots/list } }
  eventually: { within: 10s, every: 100ms }
  expect:
    equal: { $.count: 1, "$.entries[0].answered_by": "answers[0]" }
```

- `cli.rpc` sends one message. `{ method, params }` is a request: the driver gives it the next id of the process, 1, 2 and so on, writes it as one line, and waits for the program's response with that id until the step's deadline; its fact is `command`, `id`, `method`, `result` or `error` as the program sent it, `messages`, what else the program sent between the request and its response, at most 100 of them and 12 MiB (more makes `overflow` true, with a reason naming the `after` that reads them all with `cli.messages`), and `exited`. A response that doesn't come by the deadline makes the step ERROR `timeout`, and when it comes later it is in `cli.messages`; a program whose output ends without answering, as when it exits, gives the fact without `result` and `error`, with `exited`. `{ method, params, notify: true }` is a notification, which gets no response; its fact is `command`, `method` and `exited`. `{ reply_to: <id>, result }` or `{ reply_to: <id>, error: { code, message, data } }` answers a request the program sent and is still waiting on, such as one read with `cli.messages` and saved; its fact is `command`, `reply_to`, `method`, the request's method, and `exited`. `params` is an object or a list. `method` must be written out, without `${...}`; `params`, `result` and `error` may hold saved values and `${run.id}`, but not `${secret...}` (exit 3, CLI-03). A step that mixes the forms, such as `reply_to` beside `method`, a `result` without `reply_to`, or a reply without exactly one of `result` and `error`, is refused (exit 3, CLI-07); at run time, a `reply_to` that names no request the program is waiting on, or one already answered, is ERROR `invalid_request` (CLI-07), and so is a message after the program's stdin was closed. A message the program doesn't read before the deadline makes the step ERROR `timeout`, and one written to a program that exited is ERROR `query_error`.
- `cli.messages` reads what the program has sent: each line is an entry `{ seq, at, type, id, method, params, result, error, answered_by }`, where `seq` counts the program's lines from 1, `at` is when the driver read it, in UTC, and `type` is `request` (a `method` and an `id`), `notification` (a `method`, no `id`), `response` (an `id`, which is `null` when the program couldn't read the request, and `result` or `error`) or `invalid`. An `invalid` entry has the line as `text` and `problem`, why it isn't a message: not one JSON value, an empty line, a JSON list (a batch, which the driver doesn't read), a `jsonrpc` other than `"2.0"`, a member JSON-RPC 2.0 doesn't define, a message with a `method` and a `result` or `error`, a response with both or neither of `result` and `error`, a `null` `id` beside a `result`, or a malformed `error`, or a request whose `id` is that of one of the program's requests still waiting for a reply; a last line without its line break, when the output ends, is `invalid` too. `answered_by` is on a request the program sent once something answered it: `answers[N]`, the start's rule, or `cli.rpc`, a step's `reply_to`. The fact is `count`, the entries in scope, `entries`, at most 100 of them and 12 MiB, `last_seq`, the `seq` of the program's last line, `overflow` and `overflow_reason`, `exited`, `exit_code` and `signal` as for `cli.output`, and `stderr_text` with `stderr_truncated`, the program's stderr, of which the first 1 MiB is kept. `after: N` keeps the entries after `seq` N, such as a `last_seq` saved earlier as `"${mark}"`, and `where` keeps those whose fields match, written as for [a fake's `received`](fakes.md#reading-what-a-fake-received): `where: { $.method: tools/list, "$.params.name": { matches: "add_.*" } }`; a `where` path must start with one of the entry's fields, and a `matches` pattern must be written out (exit 3, CLI-07). Like `cli.output`, it reads what has arrived on the handle, so it counts as the state check of an act on the handle, `cli.rpc` included, and TIME-14 applies to it.
- `answers` on `cli.start` answers the program's own requests at once, as a client does for requests it handles itself, such as `roots/list`, `sampling/createMessage` or `elicitation/create`: an ordered list of at most 64 rules `{ match: { method, params }, result, delay }` or `{ match: { method, params }, error: { code, message, data }, delay }`, where the first rule whose `method` is the request's and whose `params`, paths into the request's params matched as `where` matches, hold answers it, after `delay` (1ms to 1m) when one is given. A request no rule matches waits for a `cli.rpc` with `reply_to`. A rule with both `result` and `error` or neither, an empty `params`, a `method` or `matches` with `${...}`, a `delay` outside its range, and `answers` on a command without `rpc` are refused (exit 3, CLI-07). A rule's answer that can't be written, as when the program has exited, is named in the next `cli.messages` step's summary.
- The driver keeps at most 1,000 messages, 64 MiB together, of one process, and reads a line of at most 16 MiB. Past any of them it stops reading the program's messages: `overflow` is true in every later `cli.messages` and in a `cli.rpc` left without its response, with an `overflow_reason` that says which limit and at which message, and it never resumes, since what follows can't be told apart from what was cut; then every claim on `$.entries`, `$.count` or `$.messages` but `any` and `present` fails, naming the reason. The output keeps draining, so the program doesn't block. A `cli.messages` step reads at most 100 entries and 12 MiB at once, and a response larger than the driver protocol's 16 MiB message makes the step ERROR `response_too_large`, so narrow a large read with `after` and `where`.
- The program's stdin and stdout are the protocol's: `cli.start` refuses `stdin` and `close_stdin`, `cli.run` refuses the command (exit 3, CLI-07), and `rpc` can't go with `terminal: true` or without `start: true` (exit 3, CLI-07); `cli.output`, and `cli.stdin` with `text`, on it are ERROR `invalid_request` (CLI-07). `cli.stdin` with `close: true` alone closes its stdin, the end of input that tells an MCP server to exit. `cli.signal` works as for any started command, and the handle closes as any does. `cli.rpc` and `cli.messages` on a command without `rpc` are ERROR `invalid_request` (CLI-07).
- It works the same in every binding: on this machine, through the binding's `wrapper`, `proctor-sandbox` included, which must pass stdin and stdout on (`docker run -i` does), and in the binding's `container`.
- Each `cli.rpc` acts on its command's `targets`, so it needs a later state check (EXE-07): a `cli.messages` or `cli.output` on its handle counts, since the handle opened before it, as for `cli.stdin`. `params`, `result` and `error` of `cli.rpc`, and `answers` of `cli.start`, are what the step sends, so FIX-05 treats a literal in them that a later step expects as it does one in `stdin`.

### Commands in a container

The binding's `container` runs every command of the driver in a container that is already running, such as the one the environment's `up` script started for the application, through Docker's API, as `docker exec` would, but with the driver tracking each command inside the container (feature `cli.container`):

```yaml
# the binding
drivers:
  app:
    container: { name: myapp-1-desktop-1, socket: /var/run/docker.sock }
```

- `name` is the container's name or ID, and `socket` the path of Docker's Unix socket; the driver reads neither `DOCKER_HOST` nor a Docker context, so `up` [finds the socket](#finding-dockers-socket) and writes it. When the driver becomes ready the container must be running, and from then on every command runs in that container, by its ID: one that is gone, stopped or replaced makes the step ERROR `unreachable`. A bad `name` or `socket` is refused by `run` and `validate --reuse-instance` (exit 3, CLI-02).
- `program` names a file in the container: an absolute path there, a name the container's `PATH` finds, or `${instance.dir}/...` when the container mounts the instance's folder at its own path. A name the binding's `programs` lists is refused (exit 3, CLI-02), since that entry's file is on this machine and isn't what would run in the container. When the driver becomes ready, and again before every run, it checks in the container that the program is there, a regular file and executable, and the driver isn't ready, or the step is ERROR `invalid_request`, naming the container, when it isn't (CLI-01), so nothing of it needs to be on this machine. `dir` is an absolute path in the container or `${instance.dir}`; without one the command starts in the container's working folder. A `program` or `dir` from the repository root is refused (exit 3, CLI-02).
- The command runs as the container's user, with the container's own variables, as `docker exec` gives them, and the ones its `env`, `fixed_env` and `step_env` give, which the driver hands Docker in its request, never on a command line; Proctor's own `PATH`, `HOME` and `TMPDIR` aren't passed.
- The container needs `/bin/sh`, a POSIX shell: the driver runs it to check the program, to start the command, and to send signals. To follow a link, an `observe` command also needs a `readlink` that takes `-f` on the container's `PATH`, as Debian and Alpine have: when it gives no answer for a program, file or folder that is a link, the driver isn't ready or the step is ERROR `invalid_request` (CLI-04). A command without a terminal enters the container once: a shell makes the check with the container's own variables, answers, and waits, and it starts the program, in `dir` and with the command's variables, only when the driver has accepted the answer, so nothing of a refused command runs. The driver enters twice, once to check and once to start, when the command has `terminal: true`, when it is given an empty `HOME` or a variable a shell keeps itself, such as `PWD`, `SHLVL`, `RANDOM` or `OPTIND`, when the container has a `SHLVL` of its own, and when the one entry gives no answer, such as for a missing `dir`. For a command without a terminal, a shell stays the program's parent, in the program's process group, so it can tell the driver at once that the program ended, with its exit code: Docker alone would report the end only when every child that holds the output has closed it, up to 2 s later. So `exited`, `duration_ms` and the output are what they'd be on this machine (feature `cli.program_end`), and after a `cli.start` whose program has ended, a `sleep` keeps the output open for what the program left running, until the handle closes. The program itself is started with `exec`, so it gets its arguments as given; it isn't the first process of its group, so its own call to `setsid` takes it out of the group, and then only the SIGKILL at the deadline or the close reaches it. With `terminal: true` the shell replaces itself with the program instead. When Docker reports the command's end but not the rest of its output within 10 s, or within 200 ms of a SIGKILL, the fact has `stdout_truncated`, `stderr_truncated` and `overflow`, and its reason says so, so a claim on the text fails. The command runs in a process group of its own in the container, which `docker exec` gives it, and the deadline's SIGTERM, SIGCONT and SIGKILL, `cli.signal`, and the close at the end of a scenario reach that group inside the container, and `cli.signal` with `to: program` the program's process there, as they reach one on this machine ([Processes](#processes)); once the program exits, the group is killed, so nothing it started outlives the step, and a `cli.run` whose group the driver couldn't kill, such as when Docker didn't answer within 10 s, or whose kill hadn't finished half a second after the step's deadline, so the driver answers before Proctor stops it, is ERROR `driver_failed`, saying so and what the kill was waiting on, since something the command started may still run (CLI-07); a container that has stopped or is gone, such as one the command stopped itself, runs nothing, so that isn't a failure. Each of these goes through Docker's API, and `duration_ms` counts only the program's run, so when the calls before the command started or after it exited take 1 s or more, the step's summary says how long each took. A keeper process on this machine, in a session of its own, kills each group still running when the driver ends, however it ends, such as when Proctor is killed.
- These differ from a run on this machine: an input that ends at once, as without `stdin`, is `/dev/null` there, not a pipe; the fact has no `signal`, `cpu_user_ms`, `cpu_system_ms` or `max_rss_kib`, and the exit code is the shell's or Docker's, so a program that a signal ended exits 128 plus the signal's number, such as 137 after SIGKILL or 143 after SIGTERM, not -1. `killed` means the program was still running when SIGKILL was sent.
- `network: none` is refused (exit 3, CLI-06): the container has its own network, which whoever starts it cuts, as `docker run --network none` does.
- CLI-04 reaches the repository through the container's mounts: an `observe` command's program, or a file or folder an argument or a step's `env` value names, that lies, with links followed in the container and on this machine, in a folder the container mounts from the repository's unprotected tree, a folder that holds such a mount, and a runner whose working folder, or a folder above it, is in such a mount and holds, or could hold, its project file as above, make the driver not ready or the step ERROR `invalid_request`. The container's other files, its image's included, are the environment's, as the application's are, so `proof observe_files` doesn't cover what the image holds, which may come from the tested commit. Nor does it cover what already runs in the container as the same user, such as the application: that user can write to the pipes of a command's shell, and so change which program runs, its output and its exit code. Where the application's code isn't trusted, run the `observe` commands in a container the application doesn't run in.
- `proof sandbox` is `proven` when Docker reports the container unprivileged, in PID, IPC, network and UTS namespaces of its own, joined with no other container's, with no added capability, device, device cgroup rule or device request (such as `--gpus`), no `unconfined` `seccomp`, `apparmor` or `systempaths` option and no `label=disable`, and no mount whose source or destination is named as Docker's socket (a `.sock` name holding `docker`) or is a folder that holds it (`/`, `/run`, `/var/run`, `/var`, `/run/host-services`, a `.docker` folder and its `run` and `desktop`, and `/var/lib/docker`, `/run/user` and any path in either, also as Docker Desktop writes them, under `/host_mnt` or `/private`). A volume counts by its options, not by where Docker keeps it: a `local` one reaches the socket only when it is a bind of such a path (`-o o=bind -o device=…`, the mount's `subpath` included), and one of another driver isn't proven (feature `sandbox.container_gaps`). The rule reads only paths, so Docker's socket under another name in another folder, such as `-v /srv/x.sock:/tmp/y.sock`, isn't caught, and the binding mustn't give a container one. Its detail names the container, its image, user and network and each mount, read-only or writable. Otherwise it is `unproven`, naming what fails. It proves what Docker reports when the driver becomes ready, not Docker's own isolation, nor what the image, the mounts and the network give a command. `proof processes` says how the groups are stopped.
- In authoritative mode a binding `container` stands in for a `wrapper` (MODE-06), since every command runs in the container, never on the job's host, only with `sandbox: proven`: with `unproven`, such as for a privileged container, which can reach the host, the run stops before the first scenario (exit 4, MODE-06). The container belongs to the environment the base's `up` started, where the tested commit's application runs already, so a command adds nothing a pull request's code couldn't do there; INT-23 still keeps unapproved commands from starting ([A cli suite](../../guides/ci-github.md#a-cli-suite)).

#### Finding Docker's socket

`/var/run/docker.sock` isn't there on every machine, such as with rootless Docker or colima. Have `up` ask Docker's client, which knows `DOCKER_HOST` and the context in use, and write the answer into the binding as `socket`:

```sh
host=$(docker context inspect --format '{{.Endpoints.docker.Host}}')
case $host in
unix://*) socket=${host#unix://} ;;
*) echo "up.sh: Docker is at $host, not at a Unix socket" >&2; exit 1 ;;
esac
```

### proctor-sandbox

`proctor-sandbox`, shipped with `proctor` (feature `sandbox`), runs one program in a Docker container that has no network and can change nothing outside the folders it is given. It refuses an image that declares a `VOLUME` no `--tmpfs`, `--ro` or `--rw` covers by the same path (exit 125), such as most database images, since Docker would mount writable disk there (feature `sandbox.image_volumes`). It is the cli driver's `wrapper` for an authoritative run ([A cli suite](../../guides/ci-github.md#a-cli-suite)), and runs by hand too:

```sh
proctor-sandbox --image docker.io/library/debian:bookworm-slim@sha256:<digest> \
  --ro "$(pwd -P)" --rw /srv/work --env GOFLAGS -- /bin/sh -c 'ls; id'
```

It takes these options, then `--`, then the program and its arguments, and no other, so no Docker option such as `--privileged`, `--network` or `--volume` can be given:

- `--image`, required: the image, pinned by digest (`<name>@sha256:<digest>`) or an image ID (`sha256:<digest>`). It must be on the machine already (`docker pull` it first): the sandbox never pulls.
- `--ro PATH` and `--rw PATH`, each as often as needed: a folder or a regular file, mounted at its own path, read-only or writable. An authoritative run reads these two options' values, up to `--`, in any `wrapper`'s arguments, and refuses one that overlaps its `TMPDIR` or `--received`, holds its `--report`, `HOME` or its cache folder, or, given with `--rw`, holds a folder on `PATH` (exit 3, MODE-06). So [`${instance.dir}`](../../guides/environments.md#instance-names-and-folders), which is in that `TMPDIR`, is out of a sandboxed command's reach there.
- `--tmpfs PATH:SIZE`, at most 8 times: an empty folder in memory at `PATH`, of at most `SIZE` (`k`, `m` or `g`, such as `/data:64k`), so a program that fills it gets `No space left on device` ([A full or read-only disk](../../guides/environments.md#a-full-or-read-only-disk), feature `sandbox.tmpfs`). Its files count against `--memory`, so it can't be larger; it can't be `/` or `/tmp`, hold or sit inside a folder given with `--ro` or `--rw`, or be given twice.
- `--env NAME`, as often as needed: a variable passed to the program, its value read from the sandbox's own environment, never written on a command line.
- `--memory SIZE` (`2g` by default, in `m` or `g`) and `--pids N` (512 by default, 16 to 65536): the container's memory, with no swap, and how many processes it may run.

The sandbox runs the container with a terminal (`docker run -t`) when its own stdin is one, as for a command with `terminal: true`, and without one otherwise. The container has no network, a read-only root, every capability dropped, `no-new-privileges`, the caller's user and group, Docker's init as its first process, so a signal reaches the program, and a private `/tmp` as large as the memory limit. The program gets `HOME=/tmp`, `TMPDIR` the first `--rw` folder, or `/tmp` without one, the image's `PATH`, and no other variable that `--env` doesn't name, but `TERM` when the sandbox runs with a terminal. It runs as given, with the image's entrypoint cleared, in the caller's current folder, which, its links resolved, must be inside a `--ro` or `--rw` folder. stdin, stdout and stderr pass through, and the exit code is the program's: 125 when the sandbox or Docker couldn't start it, 126 or 127 when the program couldn't be run, and 128 plus the signal's number when a signal stopped it. A signal sent to the sandbox, or to its process group, reaches the program once.

The container is named `proctor-sandbox-<16 hex digits>` and removed when the program ends. When the sandbox is killed instead, such as by the cli driver's SIGKILL at a deadline, which leaves a plain `docker run`'s container running, a watcher in a session of its own removes the container within a second or two.

Before Docker runs, it refuses (exit 125):

- an option it doesn't know, a value missing, an image without a digest, `--memory` or `--pids` out of range, a `--tmpfs` the option above refuses, and no `--`;
- a path that isn't clean and absolute, `/`, one holding a comma, a quote, a backslash or a control character, one with a symbolic link anywhere on it, one that is neither a folder nor a regular file, such as Docker's socket, one named as Docker's socket or a folder that holds one by the rule the cli `container` proof uses ([Commands in a container](#commands-in-a-container)), such as `/run`, `/var/run`, `/var`, `/var/lib/docker` or `/run/user/<uid>`, and one that holds a place where a Docker client of this user finds a socket, with its links resolved, whether or not a daemon serves one there yet: `/var/run/docker.sock`, rootless Docker's `/run/user/<uid>/docker.sock`, and Docker Desktop's `~/.docker/run/docker.sock` and `~/.docker/desktop/docker.sock` (a socket elsewhere, such as in an `XDG_RUNTIME_DIR` outside `/run/user`, isn't recognized), since a command can reach a socket in a read-only folder as far as its permissions allow, and runs as the caller's group, which may be the socket's (feature `sandbox.socket_folders`), one given twice, and any path inside a `--rw` folder, where a command could swap it for a link to elsewhere before the next container mounts it;
- `--env HOME` or `TMPDIR`, which it sets itself, and a `DOCKER_`, `LD_` or `DYLD_` variable, which would change how `docker` runs on the host;
- a current folder outside the mounted folders.

It runs `docker` from a fixed place, the first of `/usr/bin/docker`, `/usr/local/bin/docker`, `/opt/homebrew/bin/docker` and `/Applications/Docker.app/Contents/Resources/bin/docker` that is there, never one on `PATH`, with only a fixed `PATH`, an empty Docker configuration and the variables `--env` names. So a command's own `PATH`, `HOME` or `DOCKER_HOST` can't choose which program or which Docker runs it: it uses Docker's default socket, `/var/run/docker.sock`. Rootless Docker, and a Docker reached through `DOCKER_HOST` or a context, aren't supported.

It is built for Linux with Docker, such as a CI runner. On macOS it works with Docker Desktop, with the default socket allowed (Settings, Advanced, "Allow the default Docker socket to be used") and each mounted path in a folder Docker Desktop shares (`/Users`, `/Volumes`, `/private` and `/var/folders` by default). Paths are given without links there too, so `/private/tmp/x` rather than `/tmp/x`. An image for another platform than Docker's prints Docker's platform warning on stderr.

#### The sandbox proof

When the binding's `wrapper` is `proctor-sandbox`, as `[<folder>/proctor-sandbox, --image, <image>, ..., --]`, the cli driver checks its options when it starts, as the sandbox would, and that they end with `--`, after which the driver gives each command's program and arguments (CLI-02). It also refuses a command whose `fixed_env` sets an `LD_` or `DYLD_` variable, which would load a library into the sandbox on the host (CLI-02). The report then has `proof sandbox: proven`, naming the image, the folders, the variables and the limits.

The driver knows the sandbox by its SHA-256 alone. `scripts/build.sh` and the release build `proctor-sandbox` first and build its SHA-256 into the cli driver, whose own SHA-256 is built into `proctor` (INT-17), so nothing a pull request controls sits between the `proctor` the job pinned and the program that starts each container: the binding, which the base commit's up script writes, names the wrapper and its options; the driver hashes the program when it starts and before every run; and the sandbox takes from a command only its program, arguments, folder and the variables `--env` names, never which Docker runs it or what Docker is asked for. A `proctor-sandbox` from another build, or any other wrapper, stays `sandbox: unproven`, and so does every wrapper under a cli driver built without `scripts/build.sh`.

`proven` covers what the driver asks Docker for. It doesn't prove Docker's own isolation, since the container shares the host's kernel, nor what the image holds beyond its digest, nor what the mounted folders hold, such as a token left in the checkout, which the job keeps out of them. A command with `network: none` runs the sandbox under the driver's restriction too, which `docker` doesn't mind, since it reaches Docker through its socket.

## Compose jobs

The `compose` driver runs a one-shot job, such as a nightly invoice run, an import or a report, as a service of the environment's Docker Compose project, and checks its exit code, its output and, through other drivers, what it changed (feature `compose`). The driver makes the `docker` call itself, so the same specification runs in a local run and in an [authoritative one](../../guides/ci-github.md#a-suite-with-one-shot-jobs), where the tested commit chooses only the job's image, which the binding pins, and the arguments its specifications pass. Its policy in `proctor.yaml` declares each job:

```yaml
drivers:
  jobs:
    official: compose
    policy:
      jobs:
        invoices: { service: invoices, kind: act, targets: [invoices], extra_args: 1, timeout: 1m }
```

```yaml
- id: invoices
  do: jobs.run
  with: { job: invoices, args: ["${run.id}"] }
  expect: { equal: { $.exit_code: 3, $.stdout_json.sent: 2, $.stdout_json.failed: 1 } }
# ... and a later step that reads what the job wrote (EXE-07)
```

The binding, which the environment's `up` writes for each instance, names the instance's Compose project, the files `up` started it with, and the variables those files interpolate, and pins the job's image by its ID, the one the build gave:

```yaml
drivers:
  jobs:
    project: shop-proctor-01
    files: [/tmp/proctor-instances/shop-proctor/base-x1y2/proctor/environments/compose.yaml]
    values: { APP_IMAGE: shop:tested, APP_PORT: "20000" }
images:
  invoices: { built_digest: "sha256:<the image ID>" }
```

- A job names a `service` of the Compose files, which may be in a profile of its own (`profiles: [jobs]`) so `up` doesn't start it. Its `kind` is `act`, with `targets` (EXE-07) and optionally `destructive: true` (EXE-09); `observe` is refused (COMPOSE-01), since a job runs the tested image, so what it reports is no check of the application: read what it changed with another driver, which a relation in `proctor.yaml` ties to the job's targets ([State checks across drivers](../specifications.md#state-checks-across-drivers)). `args` are fixed and a step adds at most `extra_args` (0 to 64) after them; together they replace the service's `command`, and without any the service's own runs. `timeout` (at most 10m) and `grace` (0s to 1m, 2s by default, at most half the `timeout`) work as a cli command's do (TIME-13), and `log_level` (`INFO` by default) is the level of a stderr line that isn't JSON in the application log. `start: true` lets a step start the job and work with it while it runs ([Started jobs](#started-jobs)), and `outputs` lists the files and folders the driver copies out of its container for the fs driver to read ([Job outputs](#job-outputs)).
- `<name>.run` takes `job`, `args` and `stdin` (text, at most 1 MiB). `${secret...}` in `args` or `stdin`, a control character other than tab, line feed and carriage return in an argument, and a step that doesn't expect `$.exit_code` in `equal` are refused (exit 3, COMPOSE-04); a job's secrets come from its service's environment. FIX-05 applies to what `args` and `stdin` send, as for any act.
- The binding: `project` (the instance's Compose project, such as `$PROCTOR_INSTANCE_NAME`), `files` (clean absolute paths to regular files), `project_directory` (the first file's folder by default), and `values: { <NAME>: <value> }` or `<NAME>_env: <VARIABLE>` for each variable the files interpolate, a secret one scrubbed from the report. A variable named `PATH`, `HOME` or `TMPDIR` or starting with `DOCKER_`, `COMPOSE_`, `BUILDKIT_`, `LD_` or `DYLD_` is refused (exit 3, COMPOSE-02), since it would change how `docker` runs rather than what the files say. In authoritative mode the files, `project_directory` and `outputs_dir` must be outside the checkout (MODE-01), as the [base commit's environment](../../guides/ci-github.md#the-environment-from-the-base-commit) gives them. `outputs_dir` is the folder a job's `outputs` are copied into ([Job outputs](#job-outputs)). Proctor adds `images`, from the binding's `images.<service>.built_digest`, and `app_log`, from `app_logs.file`; a binding that sets either itself exits 3.
- When the driver starts, `docker compose config` resolves each job's service from the files and values, and the service may have only settings that keep the job inside its container (COMPOSE-03, exit 3). It may set `command`, `entrypoint`, `environment`, `env_file`, `working_dir`, `user`, `group_add`, `labels`, `annotations`, `hostname`, `domainname`, `extra_hosts`, `dns`, `dns_search`, `dns_opt`, `expose`, `healthcheck`, `init`, `stop_signal`, `stop_grace_period`, `read_only`, `tmpfs`, `shm_size`, the memory, CPU and process limits, `ulimits`, `platform`, `cap_drop`, `mac_address`, `security_opt` only as `no-new-privileges` in any form Docker takes (`no-new-privileges`, with `:true`, `=true`, `:false` or `=false`), which the driver replaces with one `no-new-privileges:true` (feature `compose.no_new_privileges`), `deploy` only as `resources` limits and reservations of `cpus`, `memory` and `pids`, and `logging` only with the `json-file`, `local` or `none` driver; `image`, `build`, `pull_policy`, `profiles`, `depends_on`, `ports`, `restart`, `container_name`, `scale`, `tty` and `stdin_open` are taken or left out as below. Its mounts may be a `tmpfs`, a named volume of the files without `driver`, `driver_opts` or `external`, or a read-only bind of a regular file that isn't a symbolic link; its `secrets` and `configs` may come from `environment`, `content` or such a file; its networks may be any of the files' but Docker's `host` network. Every other setting is refused by name, such as `privileged`, `cap_add`, `devices`, `network_mode`, `pid`, `ipc`, `userns_mode`, `sysctls`, `volumes_from`, `runtime` and `use_api_socket`, and so is a bind of a folder or of Docker's socket: a read-only bind of the socket, a folder that holds it and a secret read from it all still reach Docker. A setting Compose adds in a later version is refused until the driver knows it.
- Each step runs the resolved service, from a file the driver writes in a folder of its own, `$TMPDIR/proctor-compose-<the container's 16 hex digits>` (mode 0700), and removes afterwards, with `docker compose run -T --no-deps`, as a container named `proctor-job-<16 hex digits>` with the label `proctor.job=<job>`. The driver sets `no-new-privileges`, and a 2 GiB memory limit and a 512-process limit when the service gives none. It never starts, recreates or changes another service and publishes none of the job's ports, and the driver is ready only once each network the job joins exists and, unless it is external, belongs to the project, so no job runs before the environment is up.
- With `images.<service>.built_digest` in the binding, the job runs that image ID in place of the service's `image`, without `build` and never pulled: a pinned image that isn't on the machine refuses the run (COMPOSE-03), and a container that ran another image makes the step ERROR. An authoritative run requires the pin for every job's service (REP-11). Without it, in a local run, the job runs the service's image as Compose resolves it, `build` and `pull_policy` included, and the fact's `image` names what ran.
- A job is stopped by the driver, not through Compose, whose client doesn't pass a signal on: at its deadline less its `grace`, the driver sends the service's `stop_signal` (SIGTERM by default) to the container, and at the deadline SIGKILL. The container is removed after every run, with the unnamed volumes its image declares, however it ended, and a watcher, `proctor-driver-compose -container-watch` in `ps`, removes every job container, and its Compose file's folder, when the driver ends without doing so, such as when Proctor stops it after a call timed out or is killed itself; it removes only the containers and folders of jobs its own driver started, so another driver's running jobs are left alone.
- The fact is `job`, `service`, `image` (the ID that ran), `exit_code` (from Docker, not from Compose, whose own failures also exit 1: a job Compose couldn't start is ERROR `query_error`, with Compose's message), `duration_ms` (from the container's start to its exit, as Docker records them, so Compose's own start of about half a second doesn't count), `timed_out`, `killed` (still running at the deadline, so SIGKILL stopped it), `oom_killed`, and `stdout_text`, `stdout_json`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow` and `overflow_reason`, kept as a [cli command's](#cli-checks) are, and `outputs_folder` and `outputs` for a job with `outputs`. Compose writes a line feed on stderr after a job that exits with another code than 0, which the driver drops.
- When `proctor.yaml` has `app_logs` and the binding gives `app_logs.file`, each line the job writes on stderr is appended to that file as it arrives: a JSON object as it is, any other line as `{"level":"<log_level>","msg":"<the line>","service":"<service>","stream":"stderr"}`, and an empty line not at all. The scenario's [app-log check](../../guides/specifications.md#application-logs) reads them, so an `ERROR` line fails it unless `expect_logs` lists it, and `stderr_text` holds the same text.
- The driver runs `docker` only from a fixed place, the first of `/usr/bin/docker`, `/usr/local/bin/docker`, `/opt/homebrew/bin/docker` and `/Applications/Docker.app/Contents/Resources/bin/docker`, never one on `PATH`, with a fixed `PATH` and the Docker configuration under Proctor's `HOME`, so Docker Desktop's context works. It needs Compose v2.20 or later.
- The report has `proof job_container: proven`, naming each service's networks, its mounts, each volume and tmpfs read-only or writable, its limits and each job's `outputs`: the driver resolved the service itself and asks Docker for nothing outside the list above. It doesn't prove Docker's own isolation, since the container shares the host's kernel, what the image holds, or where the networks reach: cut a job's internet with an `internal: true` network in the Compose files. `proof pinned_image` is `proven` when every job's service ran the binding's `built_digest`, and `unproven` otherwise, naming the services that ran unpinned. [`proctor report verdict --proof job_container --proof pinned_image`](../../guides/ci-github.md#the-verdict) requires both.

- `<name>.run` (`job`, `args` up to the job's `extra_args`, `stdin` up to 1 MiB; act; fact `job`, `service`, `image`, `exit_code`, `duration_ms`, `timed_out`, `killed`, `oom_killed`, `stdout_text`, `stdout_json`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow`, `overflow_reason`, `outputs_folder`, `outputs`). `<name>.start` (`as`; `with` as `<name>.run`, on a job with `start: true`; act; fact `job`, `service`, `image`, `started`), `<name>.output` (`on`; observe, accumulates; fact `job`, `service`, `image`, `exited`, `exit_code`, `duration_ms`, `timed_out`, `killed`, `oom_killed`, `stdout_text`, `stdout_json`, `stderr_text`, `stdout_truncated`, `stderr_truncated`, `overflow`, `overflow_reason`, `outputs_folder`, `outputs`) and `<name>.signal` (`on`; `signal`: TERM, INT, HUP, QUIT, KILL, USR1 or USR2; act; fact `job`, `signal`, `running`), at most 16 started jobs open at once; see [Started jobs](#started-jobs). Policy `jobs: { <name>: { service, kind (act), targets, destructive, args, extra_args (0 to 64), timeout (at most 10m), grace (0s to 1m, default 2s; at most 5s with start), log_level, start, outputs (at most 16 absolute paths) } }`, at most 100 jobs; binding `project`, `files`, `project_directory`, `values`, `<NAME>_env`, `outputs_dir`, and `images` and `app_log`, which Proctor sets.

### Started jobs

`start: true` on a job lets a step start it and work with it while it runs, for a check that needs jobs to overlap, such as a lock that keeps a second run out while the first holds it: a start step opens a handle the step names with `as`, and later steps of the scenario read the job's output and signal it with `on`, as a cli command's [processes](#processes) work, with the job's container in place of a process group (feature `compose.processes`):

```yaml
        invoices: { service: invoices, kind: act, targets: [invoices], extra_args: 1, timeout: 1m, start: true }
```

```yaml
- id: first
  do: jobs.start
  as: first
  with: { job: invoices, args: ["${run.id}"] }
  expect: { equal: { $.started: true } }
- id: first-holds-the-lock
  do: db.query
  with: { connection: main, query: "select holder from locks where name = 'invoices'" }
  eventually: { within: 10s, every: 200ms }
  expect: { equal: { "$.rows[0].holder": "${run.id}" } }
- id: second
  do: jobs.run
  with: { job: invoices, args: ["${run.id}-2"] }
  expect: { equal: { $.exit_code: 75 }, contains: { $.stderr_text: already running } }
- id: first-done
  do: jobs.output
  on: first
  eventually: { within: 1m, every: 500ms }
  expect: { equal: { $.exited: true, $.exit_code: 0 } }
- id: one-run
  do: db.query
  with: { connection: main, query: "select count(*) as runs from invoice_runs where tag like $1", args: ["${run.id}%"] }
  expect: { equal: { "$.rows[0].runs": 1 } }
```

- The start step takes what `<name>.run` takes and goes through the same checks (COMPOSE-04), and returns once the job's container has started, so the steps after it run while the job does. Its fact is `job`, `service`, `image`, the ID the container runs, which must be the binding's pin, and `started`. A job whose container doesn't start is ERROR `query_error` with Compose's message, and one not started by the step's deadline ERROR `timeout`. A start step on a job without `start: true`, and a `start: true` no start step uses, are refused (exit 3, COMPOSE-05).
- The start and signal steps act, and need a later state check (EXE-07) of what the job changed, read with another driver as for `<name>.run`: what the job prints is no check of the application, so an output step doesn't count as one. `destructive: true` puts the start step under EXE-09, and FIX-05 applies to what `args` and `stdin` send. In a table, a handle is refused in `setup` and `teardown` and in a table whose rows are one step (HND-08).
- The output step reads what the job has written so far and observes, so sample it with `eventually`: its fact is `job`, `service`, `image`, `exited`, `duration_ms` (since the start while the job runs, and Docker's start to exit once it has exited), `timed_out` and `killed` as for `<name>.run`, and the streams; once the job has exited, also `exit_code`, `oom_killed`, `stdout_json` when stdout holds one JSON value, and `outputs_folder` and `outputs`, which the first output step that sees the job exited copies. What it reports only grows, so `eventually` needs an expectation that holds only once something arrived (TIME-14): pair `$.exit_code` with `$.exited: true`.
- The signal step sends `TERM`, `INT`, `HUP`, `QUIT`, `KILL`, `USR1` or `USR2` to the container's first process with `docker kill --signal`; its fact is `job`, `signal` and `running`, false when the job had already exited and nothing was sent. A shell or program running as the container's first process doesn't get the default action of `TERM` or `INT` unless it handles them; `init: true` on the service puts Docker's init first, which passes the signal on. A start step's `stdin` is written to the job and then closed.
- A started job runs until its scenario ends: after the cleanup and teardown steps, which can still use it, its handle closes, and the driver sends the service's `stop_signal` (SIGTERM by default), waits up to the job's `grace` (at most 5s with `start: true`, since Proctor waits at most 11 s for a close, exit 3, COMPOSE-05), kills the container and removes it. The driver answers the close within 10 s, so Proctor, which waits 11 s, never has to stop it: a close that hasn't finished by then, as when Docker is slow to stop or remove the container, is reported `failed`, and the driver goes on removing the container. The job's `timeout` is the longest it runs, as for `<name>.run`. When the driver ends without closing the handle, its watcher removes the container. A close that couldn't stop or remove the container is reported `failed`, and a passing scenario becomes ERROR `handle_close_failed` (COMPOSE-05, [Handles](../driver-protocol.md#handles)).
- A scenario has at most 16 started jobs open at once, and a 17th start step is ERROR `invalid_request` (COMPOSE-05).
- The report lists each started job under the scenario's `handles`, with its close result, and has `proof processes: proven`, naming the jobs with `start: true`. `proctor diff` lists a job gaining `start: true` as a weakening (`start_allowed`), as it does a cli command's, and in authoritative mode a change to it is a protected change like any to `proctor.yaml`.

### Job outputs

A job's service may not bind a host folder (COMPOSE-03), so what a job writes stays in its container. `outputs` lists the files and folders in the container to bring out: after the job exits, the driver copies them into a new folder under the binding's `outputs_dir`, where the [fs driver](#file-checks) reads them, such as a report file the job writes, or a fake driver of mode `spy` reads the records of a [`proctor-spy`](fakes.md#programs-the-application-starts) in front of a program it runs (feature `compose.outputs`):

```yaml
# proctor/proctor.yaml
drivers:
  jobs:
    official: compose
    policy:
      jobs:
        invoices: { service: invoices, kind: act, targets: [invoices], outputs: [/out/summary.json] }
  files:
    official: fs
    policy:
      roots: [jobs]
relations:
  - act: { driver: jobs, target: invoices }
    shows:
      - { driver: files, target: root/jobs }
```

```yaml
# the binding, written by up after mkdir "$PROCTOR_INSTANCE_DIR/job-outputs"
drivers:
  jobs:
    project: shop-proctor-01
    files: [/tmp/proctor-instances/shop-proctor/base-x1y2/proctor/environments/compose.yaml]
    outputs_dir: /tmp/proctor-instances/shop-proctor/01/state/job-outputs
  files:
    roots: { jobs: /tmp/proctor-instances/shop-proctor/01/state/job-outputs }
```

```yaml
- id: invoices
  do: jobs.run
  with: { job: invoices }
  expect: { equal: { $.exit_code: 0, "$.outputs[0].exists": true } }
  save: { out: $.outputs_folder }
- id: summary
  do: files.read
  with: { root: jobs, path: "${out}/out/summary.json", format: json }
  expect: { equal: { $.json.sent: 2 } }
- id: sent
  do: db.query
  with: { connection: main, query: "select count(*) as sent from invoices where status = 'sent'" }
  expect: { equal: { "$.rows[0].sent": 2 } }
```

- `outputs` holds at most 16 clean absolute paths in the container, none of them `/` and none inside another (exit 3, COMPOSE-01). A path is copied from the exited container with `docker cp`, from the container's own files or a named volume mounted there; a tmpfs is gone once the container exits, so nothing on it is.
- `outputs_dir` is a clean absolute path to a folder that exists and isn't a symbolic link, required when a job lists `outputs` (exit 3, COMPOSE-02). Give each instance its own, such as `$PROCTOR_INSTANCE_DIR/job-outputs`, made by `up`, and the fs driver a root on it. In an authoritative run the base commit's `up` names it, as it writes the rest of the binding, and it must be outside the checkout (MODE-01), so what a job writes can't land among the files the run reads.
- Each run copies into a new folder, `<job>-<16 hex digits>`, under `outputs_dir`, keeping each path below it, so `/out/summary.json` lands at `<folder>/out/summary.json`, and no run overwrites another's, two started at once included. The fact's `outputs_folder` names the folder: save it and read under it.
- The driver writes every file and folder itself from `docker cp`'s archive, with its permissions less group and other write. It never writes a symbolic link, hard link, device or other entry, and copies at most 4096 files and 64 MiB a run; what it leaves out it counts.
- `outputs` in the fact has one entry for each path, in the policy's order: `path`, `exists` (false when the job left nothing there), `files` and `bytes` copied, `skipped`, and `reason` when the path wasn't there or something wasn't copied. A `docker cp` that the step's deadline or its own limit of a minute cuts off is ERROR `timeout`, one that fails otherwise ERROR `query_error`, and an `outputs_dir` that is no longer a folder ERROR `driver_failed`. `<name>.run` copies when the job exits, a timed-out one included; a started job is copied by the first output step that sees it exited, and one no such step reads isn't copied.
- A job killed at the step's deadline leaves no time to copy, so its fact has no `outputs_folder` and no `outputs`, and the step's summary says so; `timed_out` and `killed` tell why. A job stopped at its own shorter `timeout` is copied as any other.
- An output holds what the job wrote, as its stdout does, so a read of it checks what the job reported, not what it changed: read that in the application's stores with another driver.

## Docker checks

The `docker` driver reads containers, networks and volumes from Docker's Engine API, with six operations: `container`, `network` and `volume` take a `name`, and `containers`, `networks` and `volumes` take optional `labels` and `has_labels`. Its policy in `proctor.yaml` names the labels that make an object visible:

```yaml
drivers:
  docker:
    official: docker
    policy:
      scope:
        - { label: com.docker.compose.project, value: shop-proctor }
        - { label: com.example-shop.environment, value: shop-proctor }
```

An object is visible when it carries at least one listed label with exactly that value; a value can hold `${instance.name}` or `${instance.index}`, which Proctor fills in before the driver starts, and no other reference ([References](../specifications.md#references-and-tables)), and must hold one of them for a run on several [instances](../../guides/parallel-instances.md#give-each-instance-its-own-state) (ENV-03). Everything else reads as not found, and a visible object's reference to one outside the scope (a network member, a network, a mounted volume) is shown without its name. The binding names Docker's Unix socket, with no default and no fallback to `DOCKER_HOST` ([Finding Docker's socket](#finding-dockers-socket)):

```yaml
drivers:
  docker:
    socket: /var/run/docker.sock
```

A fact holds a fixed projection of each object's settings (user, read-only root, capabilities, security options, limits, restart policy, networks with their addresses, mounts, labels as `{ key, value }` lists), and never its environment, command, entrypoint, healthcheck command, log options or host paths. A bind shows only as `source: docker_socket` or `host_path`; it reads `docker_socket` (and the container `docker_socket: true`) when its destination is `/var/run/docker.sock` or `/run/docker.sock`, its source is a Docker socket or a folder that holds one, by the same list as the cli driver's [`proof sandbox`](#commands-in-a-container), and the rule errs towards `docker_socket`. Each step's `request_excerpt` lists every request it sent, inspects included. The report states `proof read_only: unproven`: Docker has no read-only socket, so the driver limits itself to GET requests on a fixed list of paths, and a run needs the same trust as `docker ps`. `proctor diff` lists a scope entry added or removed as a `docker_scope_widened` or `docker_scope_narrowed` weakening, and an added driver as `driver_added`.

A volume mount reads `source: docker_socket` (and the container `docker_socket: true`) when it's mounted at one of those socket destinations, or when its volume is a `local` bind (`-o type=none -o o=bind -o device=…`) whose device, or the mount's `subpath`, is a socket or a folder that holds one. The driver reads the device only to decide this and never shows it. A container that mounts a volume outside the scope, or a volume whose driver isn't `local`, makes the step ERROR (`unsupported_result`): the driver can't read a volume outside the scope and doesn't know other volume drivers, so it can't tell whether the mount reaches the socket, and guessing `false` could pass a check that should fail. Compose doesn't give the anonymous volumes it creates (an image's `VOLUME`, or a bare `- /path` under `volumes:`) the project label, so give the containers your specifications read named volumes instead.

The socket rule reads only paths, so Docker's socket under another name and destination (`-v /srv/x.sock:/tmp/y.sock`), or bound through a folder DKR-07 doesn't list, such as the home folder, reads `host_path`. The driver can't look at what a source path names: Docker reports only the path, and on Docker Desktop that path is resolved inside Docker's VM, not on the machine running Proctor. A check like "only one container holds Docker's socket" can then pass while another container holds it too, so also assert that a container has no host bind you don't expect:

```yaml
        expect:
          equal: { "$.container.docker_socket": false }
          none: { "$.container.mounts": { source: host_path } }
```

- `docker`: ready when `/_ping` answers `OK` and Docker accepts API 1.44; `labels` takes at most 20 keys, `has_labels` 1 to 20, and both together 39; the policy's `scope` takes at most 16 entries; more than 200 objects in scope is ERROR.

## File checks

The `fs` driver reads what a command or the application left on disk, such as a project a cli command generated, so a check needs no shell script that prints files as JSON: `fs.tree` lists the entries under a path, and `fs.read` reads one file as text, lines, JSON, YAML or a `.env` file. Both observe; the driver never writes. Its policy names the roots steps may read, and the binding gives each root its folder:

```yaml
# proctor/proctor.yaml
drivers:
  files:
    official: fs
    policy:
      roots: [work]
relations:
  - act: { driver: cli, target: project }
    shows:
      - { driver: files, target: root/work }
```

```yaml
# the binding
drivers:
  files:
    roots: { work: /tmp/proctor-work }
```

```yaml
- id: layout
  do: files.tree
  with: { root: work, path: "app-${run.id}", exclude: [.git] }
  expect:
    any: { $.entries: { path: go.mod, type: file } }
    none: { $.entries: { type: symlink } }
- id: compose
  do: files.read
  with: { root: work, path: "app-${run.id}/compose.yaml", format: yaml }
  expect:
    equal: { $.yaml.services.api.image: "app:dev", "$.yaml.services.api.ports[0]": "8080:8080" }
- id: no-local-env
  do: files.read
  with: { root: work, path: "app-${run.id}/.env.local" }
  expect:
    equal: { $.exists: false }
```

- A root is a name such as `work`; the policy names 1 to 16, each used by a step (FS-01). The binding's `roots` gives each of them a clean absolute path, and no other (FS-02), such as a folder under the instance's that `up` writes into the binding, as it gives a cli command's `values` ([Instance names and folders](../../guides/environments.md#instance-names-and-folders)). `validate --reuse-instance` and `run` refuse a root inside the repository, the repository itself and a folder that holds it, compared as written and with links resolved, since the tested commit could plant there the files a step reads (exit 3, FS-02). Proctor gives the driver the repository; a binding that sets `drivers.<name>.repository` exits 3. A root must be a folder when the run starts, or the driver isn't ready, and isn't waited for. With the binding's `container`, each root is a folder in that container instead ([Files in a container](#files-in-a-container)).
- `root` is written as the policy names it, and `path` is relative to the root, `/`-separated, without `..`, `.`, an empty name, a backslash or a control character; validation refuses another (exit 3, FS-03), reading each `${...}` as one name, and at run time a path that breaks these rules once values are inserted is ERROR `invalid_request`. A path can hold `${run.id}`, saved values, identity values, `${instance.name}` and `${instance.index}`, but not `${secret...}` (FS-03) or `${fill(N)}`, which an fs step refuses anywhere in its `with` (HTTP-02). Without `path` a step reads the root itself.
- When the driver becomes ready it resolves each root's real path once, which the report's `proof rooted_reads: proven` names; a driver started again must find the same. Every read walks from the file system's root to that path and then to the step's path one name at a time, checking that each name is a folder, not a symbolic link, and that the folder it opened is the one it checked. A path that is a symbolic link reads as `type: symlink`, with the link's text in `target`, and is never followed; a path through one (`a/b`, with `a` a link) is ERROR `unsupported_result`, since the driver can't tell what it is without following it, and a root, or a folder on its way, that became a link is ERROR `query_error` (FS-04). A pipe, socket or device reads as `type: other`.
- The driver reads the content only of a regular file with one link. A file with more hard links (`links`) may share its content with a file outside the root, such as one of yours the tested program linked in, so `fs.read` of it is ERROR `unsupported_result` (FS-04), and `fs.tree` lists it without `sha256`. Hard links are counted on Unix only.
- `type` is `file` for a regular file, `folder`, `symlink` for a symbolic link, or `other` for a pipe, socket or device, in a fact and in each of `fs.tree`'s entries, as the step's summary words them (feature `fs.folder_type`).
- `fs.read` takes `format`: `text` (the default), `lines`, `json`, `jsonl`, `yaml` or `dotenv`. Its fact has `root`, `path`, `exists` and, for a path that is there, `type`, `mode` (four octal digits, such as `0644`, for a file or folder) and `target` (for a link); a file also has `size`, `links`, the `sha256` of the whole file and its content under the format's name: `text` with `text_truncated`, `lines` (each line without its `\n`; a `\r` stays), `json`, `jsonl` with `jsonl_tail` (below), `yaml`, or `dotenv`, an object of texts. A path that isn't there, or that names something inside a file, has `exists: false`. A claim on another format's field, such as `$.text` with `format: yaml`, could never pass and is refused (exit 3, FS-03).
- `json` takes one JSON value with no repeated key and no escape for half a character, such as `\ud800` without its other half. `jsonl` takes JSON Lines, such as a journal or a log: each line that ends with `\n` must hold one such value, and the fact `jsonl` lists them in order, `[]` for an empty file. A last line without `\n` is a write cut short, such as a record a crash interrupted, so it isn't parsed: it is `jsonl_tail`, as written, and `jsonl_tail` is missing when the file ends with `\n`. A blank line, or a line that isn't one JSON value, is a `parse_error` that names the line. `yaml` takes one YAML document read by YAML 1.2's core schema, so `yes` and `2001-12-14` are texts and `0o17`, `0x1F` and `007` the numbers 15, 31 and 7, with no anchors, aliases, merge keys (`<<`), explicit tags or repeated keys, and no `.inf` or `.nan`, which JSON can't hold. `dotenv` takes lines of `NAME=value`, optionally after `export` and a space, with `#` comments and blank lines: a value is plain text, cut before a space followed by `#`, which starts a comment, `'single-quoted'` as written, or `"double-quoted"` with `\n`, `\t`, `\r`, `\"`, `\\` and `\$`, on one line, and `${...}` stays as written; a name set twice is refused. A file that doesn't parse that way, or isn't UTF-8, has `parse_error`, which says where and why, and no content, so every claim on its content fails, with the reason in the step's summary; `absent: [$.parse_error]` checks that it parses.
- Content is read up to 1 MiB. Past that, `text` keeps the first 1 MiB with `text_truncated: true`, `lines` lists the lines that end before the cut, and `json`, `jsonl`, `yaml` and `dotenv` aren't parsed; each sets `overflow` and `overflow_reason`. A claim on a cut text fails (HTTP-13), and on a cut `lines` only `any`, `present` and checks on a line that is there are judged. `size` and `sha256` always cover the whole file.
- A value under a [sensitive name](../../security-model.md#what-proctor-enforces) in `json`, `yaml` or `dotenv` is hidden and scrubbed from the run's output like any fact's ([Security model](../../security-model.md#what-proctor-enforces)), so read a `.env` file with `format: dotenv`, not as text. The step's response excerpt holds the first 1 KiB of the file, except for `dotenv`, and its request excerpt the root's real path.
- `fs.tree` takes `depth` (1 to 64; 1 lists the folder's own entries), `sha256` and `exclude`, at most 32 names, each skipped with all it holds wherever it appears, such as `.git`. Its fact has `root`, `path`, `exists`, `type`, `mode` and `target` as `fs.read`'s, and for a folder `entries`, sorted by path, and `count`. Each entry has `path` (relative to the step's `path`), `type`, `size` and `links` for a file, `mode` for a file or folder, `target` for a link, and with `sha256: true` the `sha256` of each file with one link. Past 10,000 entries, past 12 MiB of answer, or, without `depth`, below 64 levels, the listing stops with `overflow: true` and `overflow_reason`, and every claim on `$.entries` or `$.count` but `any` and `present` fails.
- `fs.tree` also takes `after`, a path: it then lists only the entries whose path sorts after it, byte by byte, as `entries` are sorted, and `count` counts those. Its fact's `last_path` is the path of the last entry under the step's `path`, with `after` or without, `""` for an empty folder. Save it as a mark before an act and give it as `after` to read only what came after, such as the [`proctor-spy`](fakes.md#programs-the-application-starts) records a run wrote, which are named by the time they were written (feature `fs.tree_after`):

  ```yaml
  - id: mark
    do: files.tree
    with: { root: spy }
    expect: { equal: { $.exists: true } }
    save: { mark: $.last_path }
  # ... the act that runs the program ...
  - id: new-records
    do: files.tree
    with: { root: spy, after: "${mark}" }
    expect: { equal: { $.count: 1 } }
  ```

- Both reads are verification steps, refused in setup (FIX-03), and need an expectation (EXE-03). They report `root/<root>` as their target, so they count as an act's state check through a relation, as above (INT-20). They read files, not the application, so an [invariant](../../guides/specifications.md#environment-invariants) on them adds no app-log wait. The step's deadline bounds the read: hashing a large tree may need a longer step `timeout`. `proctor diff` lists a changed `roots` as `driver_policy_changed`.

- `fs.tree` (`root`, `path`, `depth`, `sha256`, `exclude`, `after`; fact `root`, `path`, `exists`, `type`, `mode`, `target`, `entries`, `count`, `last_path`, `overflow`, `overflow_reason`) and `fs.read` (`root`, `path`, `format`; fact `root`, `path`, `exists`, `type`, `size`, `mode`, `links`, `target`, `sha256`, `format`, `text`, `text_truncated`, `lines`, `json`, `yaml`, `dotenv`, `parse_error`, `overflow`, `overflow_reason`). Policy `roots`, 1 to 16 names; binding `roots: { <name>: <absolute path> }` for each, `container`, and `repository`, which Proctor sets. See [File checks](#file-checks).

### Files in a container

The binding's `container` reads the roots in a container that is already running instead, through Docker's archive API, so checking the application's files needs no mount on this machine and no program in the container (feature `fs.container`):

```yaml
# the binding
drivers:
  files:
    container: { name: myapp-1-desktop-1, socket: /var/run/docker.sock }
    roots: { home: /home/app }
```

- `name` and `socket` are as for [the cli driver's `container`](#commands-in-a-container), and each root is a clean absolute path in the container other than `/` (exit 3, FS-02). When the driver becomes ready, the container must be running and each root a folder reached from the container's `/` without a symbolic link, and every read goes to that container, by its ID. A root inside a folder the container mounts from the repository, or from a folder that holds it, and a root that holds such a mount, are refused, since the tested commit could plant the files a step reads (FS-02). That rule can't reach the container's image, which may be built from the tested commit, so give a root a folder the application writes while it runs, such as its home, and check what an act wrote there, named with `${run.id}`.
- Every read checks each folder from the container's `/` to the path, one name at a time, as on this machine: a link on the way is ERROR `unsupported_result`, a root that is no longer a folder reached without one ERROR `query_error` (FS-04), and a link the step names reads as `type: symlink` with its `target`, never followed. Docker then reads the path itself, as the container's root, and resolves it once more, so a folder swapped for a link between the check and the read is followed, though only within what the container sees.
- Docker's archive doesn't count hard links, so the fact has no `links`, and a file with several is read like any other: a hard link can share content only with a file on the same mount in the same container, which a program there could read itself. `fs.tree` lists a file's second name in the folder as a `file` without `sha256`.
- `fs.tree` reads the whole folder through Docker, contents included, and keeps what `depth`, `exclude` and `after` select, so a large folder takes longer than on this machine: narrow `path`, or give the step a longer `timeout`.
- `proof rooted_reads` names the container, Docker's socket and each root, and says what Docker resolves.
