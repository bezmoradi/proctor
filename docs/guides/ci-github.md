# Authoritative mode

To make Proctor a required check on GitHub:

1. Copy the reference workflow, CODEOWNERS file and environment scripts from [`examples/github/`](../../examples/github/README.md), and pin a Proctor release in the workflow ([In CI](install.md#in-ci)).
2. Rehearse the run on your machine, with the flags the workflow passes and `--base main` ([Rehearsing a run](#rehearsing-a-run)).
3. Merge them in a first pull request, before the check is required; that pull request's own verdict fails ([First pull request](#first-pull-request)).
4. Protect the target branch: require the `verdict` check and a code owner's review ([Branch protection](../../examples/github/README.md#branch-protection)).

The rest of this page says what the run checks and why each setting matters.

Authoritative mode needs GitHub Actions: without its OIDC token the run exits 4 (MODE-03). On another CI service, run plain `proctor run` in the job, whose exit code fails it. The result is local and never authoritative: the pull request's own `proctor/`, environment scripts included, decides it, so list the weakenings with `proctor diff --base <target branch> --head HEAD` and have that service require a code owner's review of the [protected files](../concepts.md).

```sh
proctor run --authoritative --config proctor/proctor.yaml \
  --environment-var "APP_IMAGE=$IMAGE" --environment-var "APP_BUILT_DIGEST=$BUILT" \
  --pr-head "$PR_HEAD_SHA" --report "$RUNNER_TEMP/report.json"
```

In this mode Proctor:

- reads every protected input from the tested commit, not the working tree;
- takes the base from GitHub's test merge commit, after checking that its second parent is the pull request head, or with `--base` refuses a base that hasn't exactly one merge base with the tested commit (exit 4, INT-09);
- lists every protected change as "approval required";
- asks GitHub's API for CODEOWNERS errors at the base, so CODEOWNERS must be merged before the first pull request it checks (see [First pull request](#first-pull-request));
- refuses a change that modifies, adds or removes a protected file, in `proctor/`, `.github/` or a `protected_paths` entry, that no rule in the base's CODEOWNERS gives an owner, since GitHub would merge it without a code owner's review (exit 4, INT-25), and lists each such file in `trust.unowned_protected_changes`, which [the verdict](#the-verdict) checks too;
- requires the job's GitHub Actions OIDC token and verifies it against GitHub's published keys, so a job without one, such as a pull request from a fork, can't give an authoritative result (MODE-03);
- reports whether the workflow that ran differs from the base branch's;
- refuses to run unless the binding the environment's `up` script writes names what the run tests (REP-11): an `image` (or each entry of `images`) with equal `built_digest` and `running_digest`, for a service a [compose job](#a-suite-with-one-shot-jobs) runs `images.<service>.built_digest` alone, which every such service needs, or, for a suite whose cli commands run the project's own program, `programs`, each entry naming a file with the SHA-256 the build gave (see [A cli suite](#a-cli-suite)). Proctor only compares the image digests, so the `up` script must read them itself, the built one from the value the trusted job passes it from its build and the running one from the container it started, as the reference workflow's does; a program's SHA-256 Proctor reads from the file itself;
- starts the environment itself, on one instance or several, with the base commit's environment scripts, copied outside the checkout, and with the tested commit's only once `--approved-head` names its head (see [The environment from the base commit](#the-environment-from-the-base-commit));
- takes each repository driver's `command`, `image` and `operations` from the base commit's `proctor.yaml` and its folder from the base commit's Git objects, and runs it in that image, or without one on the job's host with a new `HOME` and `TMPDIR`, never the tested commit's driver; a driver the base doesn't have isn't started ([In authoritative mode](repository-drivers.md#in-authoritative-mode));
- refuses a repository driver whose folder, at the base or in the tested commit, holds anything but regular files and folders, or a `.gitattributes` or `.gitignore` (INT-21);
- refuses a fake driver of mode `http`, `ws`, `grpc`, `oidc` or `mail` whose policy doesn't name the file its simulator serves (exit 4, SIM-01; [The file a simulator serves](../reference/drivers/fakes.md#the-file-a-simulator-serves)), and an http, mcp, browser or ws driver with `sim_target: true` (exit 4, SIM-02);
- with a cli driver, refuses a binding that gives it neither a `wrapper` nor a `container` (exit 3, MODE-06), and a `container` whose `proof sandbox` isn't `proven` (exit 4, MODE-06), and starts no cli command while the tested commit makes a protected change or changes a file a command names, until `--approved-head` names the tested head (exit 4, INT-23); see [A cli suite](#a-cli-suite);
- with a compose driver, runs each one-shot job itself, in the image the binding pins, from the service the base commit's Compose files define, and refuses Compose files inside the checkout (exit 3, MODE-01); see [A suite with one-shot jobs](#a-suite-with-one-shot-jobs);
- runs `git`, `docker` and `ps`, and a repository driver's `command` given by name, only from absolute `PATH` folders outside the checkout and other than the folder that holds each binding `programs` entry, and gives the drivers and the environment scripts a `PATH` without those folders, so a program the tested commit built can't stand in for one of them; a tool found only there is refused (exit 3, MODE-09). So never put the tested program's folder on `PATH`: name the program in the binding's `programs`, which the cli driver runs it from (see [A cli suite](#a-cli-suite));

In the reference workflow, what the pull request can change and what comes from the base commit:

```mermaid
flowchart TB
  subgraph tested["Tested commit: the pull request's test merge"]
    code["application source"]
    specs["proctor/: specifications, proctor.yaml, approved files"]
  end
  subgraph base["Base commit"]
    env["proctor/env/, proctor/environments/: the environment"]
    drvsrc["proctor/drivers/: repository driver source"]
    pins["proctor.yaml: environment, driver commands, images and operations"]
  end
  release["pinned Proctor release, checked by SHA-256"]
  code -->|"build job"| image["image"]
  specs --> proctor["proctor run --authoritative"]
  env -->|"copied outside the checkout"| proctor
  proctor -->|"the base's up script"| app["running application"]
  image --> app
  drvsrc -->|"copied outside the checkout"| proctor
  pins --> proctor
  release --> proctor
  proctor -->|"steps, through the drivers"| app
  proctor -->|"JSON report"| verdict["verdict job: the required check"]
```

A pull request's change to the environment, the drivers or their pins takes effect only once it is merged, or for the environment once a code owner approved it and the run gives `--approved-head` ([When the base's environment is broken](#when-the-bases-environment-is-broken)); its change to the specifications is listed as "approval required".

It always writes the JSON report and a job summary. Nothing runs while any of these checks fails. To try all of this before the first pull request, see [Rehearsing a run](#rehearsing-a-run).

These checks hold only while the pull request's code can't act as root on the job's host. An application that mounts the host's Docker socket can, and then it can rewrite the report or read the job's tokens; see [Scenarios the trusted job can't run](#scenarios-the-trusted-job-cant-run) for what that leaves.

GitHub must be configured so that nothing merges without the check and a code owner's approval:

- CODEOWNERS on the protected folder, each `protected_paths` entry, all of `.github/`, and the CODEOWNERS file itself, each rule with at least one owner (a protected file the change touches with no owner fails INT-25);
- required code-owner review with at least one required approval (with 0, GitHub doesn't enforce code-owner review), stale approvals dismissed, approval of the most recent push required, and no bypass for administrators;
- the workflow's aggregator job as the required status check, pinned to the GitHub Actions app, so a status posted with a person's token can't satisfy it;
- branches up to date before merging;
- actions pinned by commit SHA, and each job's token limited to the `permissions` it needs;
- the coding agent pushing under its own GitHub identity, one that isn't a code owner and can't approve, add the override label or administer the repository ([What it assumes](../security-model.md#what-it-assumes)).

Code owners and branch protection in a private repository need a paid GitHub plan. [`examples/github/README.md`](../../examples/github/README.md) gives these settings as a branch protection request and the results of testing them.

The reference workflow ([`examples/github/proctor.yml`](../../examples/github/proctor.yml)) builds the image in one job and verifies it in another, with a pinned Proctor release whose signed provenance and checksums it checks. The verify job takes the base from the [GitHub event](#the-github-event). A third job, `verdict`, is the required check: [`proctor report verdict`](#the-verdict) fails it if any prerequisite failed or was skipped, or the report isn't a passing authoritative one for this commit and attempt.

Copy `examples/github/` as its README says, and pin `PROCTOR_VERSION` and `PROCTOR_SHA256` to a release, the strictest pin [In CI](install.md#in-ci) describes: the workflow installs it with the `setup-proctor` action, and its verdict checks it with `--proctor-version`. The workflow handles `merge_group` too. Proctor starts the disposable environment from the base commit's scripts, never the pull request's, so merge an environment change before the change that needs it; a change that fixes a broken environment needs `--approved-head` ([When the base's environment is broken](#when-the-bases-environment-is-broken)).

## The environment from the base commit

```sh
proctor run --authoritative --config proctor/proctor.yaml \
  --environment-var "APP_IMAGE=$IMAGE" --environment-var "APP_BUILT_DIGEST=$BUILT" \
  --github-event --report "$RUNNER_TEMP/report.json"
```

An authoritative run starts the environment of [`environment`](environments.md#start-the-environment-from-proctor) itself, from the base commit, and from the tested one only with an approved head ([When the base's environment is broken](#when-the-bases-environment-is-broken)) (feature `run.base_environment`):

- Once every check above has passed, it copies `proctor/` and each `protected_paths` entry of the base's `proctor.yaml` from the base commit's Git objects, not the working tree, into a new folder outside the checkout, `base-<random>` in the checkout's folder under `$TMPDIR/proctor-instances/<name>/` ([Logs, numbers and what is left running](environments.md#logs-numbers-and-what-is-left-running)), and deletes the folder when the run ends. `base-<random>` itself is `0700`, so other users on the host can't reach the copy; the folders inside it are `0755` and each file `0644`, or `0755` when its Git mode is executable, whatever the umask, as in a checkout, so a container that bind-mounts a folder of the copy can read it as another user, or as root with every capability dropped (feature `run.base_environment_modes`). A symbolic link, a submodule or any other entry there that isn't a regular file is refused before anything starts (exit 4, INT-13).
- The base is the one the run checks against: `--base`, the first parent of the test merge with `--pr-head`, or with `--github-event` the base it takes from the [GitHub event](#the-github-event), so the environment always comes from the commit the protected changes are listed against. It takes `environment` from that base's `proctor.yaml`, not the tested commit's: its scripts `prepare`, `up` and `down`, and the base's `project` names the instance. A base without `environment`, or whose `environment` fails ENV-01, is refused (exit 3, ENV-07), so merge the environment before the pull requests that need it, as with repository drivers, or approve the pull request that adds or fixes it ([below](#when-the-bases-environment-is-broken)).
- It runs the copy's `prepare`, if there is one, then `up` on each of `--instances` instances (at most the base's `instances.max`, else exit 3, ENV-02; without the flag, as many as Proctor [chooses](parallel-instances.md#how-many-instances)), the lowest free numbers, at the same time, then the scenarios, which the instances take from one queue as in a local run ([Parallel instances](parallel-instances.md#run)), then `down` on each, and always runs `down` after an `up` that started, also when the run fails or is interrupted (feature `run.base_environment_instances` for more than one instance). The scripts run in the copy's root, so `proctor/environments/compose.yaml` or `$(dirname "$0")` names the base's file, and `PROCTOR_CHECKOUT` names the tested checkout, for what they need from it.
- The scripts get only `PATH`, without the checkout's folders (MODE-09, [above](#authoritative-mode)), `HOME`, `TMPDIR`, `USER`, `LOGNAME`, `LANG` and `LC_ALL` of Proctor's environment, and, when they are set, Docker's `DOCKER_HOST`, `DOCKER_CONTEXT`, `DOCKER_CONFIG`, `DOCKER_CERT_PATH`, `DOCKER_TLS_VERIFY` and `XDG_RUNTIME_DIR`, as a [repository driver's command](repository-drivers.md#a-command-on-this-machine) does, so `docker` in the scripts reaches the daemon Proctor's own calls reach, on a host with rootless Docker, colima or a remote daemon too; then the variables Proctor sets for them, and each `--environment-var NAME=VALUE`, or `NAME`, which passes on Proctor's own value and wins over one of those. No other variable of the job, such as `GITHUB_TOKEN` or the OIDC request token, reaches them or what they start. Pass what the trusted job built from the tested commit this way, such as an image and its digest or a program's path, never by editing a file. A name that isn't letters, digits and `_`, one Proctor sets for the scripts itself (`PROCTOR_INSTANCE…`, `PROCTOR_ENV_FILE`, `PROCTOR_SHARED_DIR`, `PROCTOR_RUN_DIR`, `PROCTOR_CHECKOUT` and `PROCTOR_MUTANT…`), one given twice, and a `NAME` that isn't set are refused (exit 3, ENV-07). The report names each one passed, never its value ([Inputs](../reference/reports.md#inputs)).
- Each instance's binding is the one its `up` writes. After every `up`, and before any driver starts, Proctor checks each one: outside the checkout (MODE-01), naming what the run tests (REP-11), with a cli `wrapper` or `container` (MODE-06), and, with more than one instance, naming the same `image`, `images` and `programs` as instance 1's, so the run tests one build (exit 3, ENV-02); each instance may name its own `environment`. The report's `instances.runs[].binding_sha256` gives each one's SHA-256. A binding that fails runs `down` and nothing else, so a base script that doesn't take the build's subject, such as one from before the variable the workflow passes, fails REP-11 instead of testing something else.
- An `up` that fails on any instance makes every scenario NOT_RUN `instance_not_started` (exit 2), with the end of the script's log on the terminal and in the report; a failing `down` exits 2 too. The report's `trust.environment` is `base` (`approved_head` for the tested commit's environment), and `instances` holds the scripts' runs, in the form a local environment run's report gives them ([Instances](../reference/reports.md#instances)).

What runs from the tested commit is what the scripts start from it: the image or program the build job built, and anything they read through `PROCTOR_CHECKOUT`. Start it where it can't act on the job's host, in a container or through the cli `wrapper`, never as a process of the scripts on the host, where it would run as Proctor's user and could change the report, the copy and `proctor` itself. A [rehearsal](#rehearsing-a-run) runs all of this on your machine.

### When the base's environment is broken

A pull request that moves the suite to a new Proctor series always needs `--approved-head`, since the base's `proctor.yaml` names the old series, which the new release refuses ([Upgrading](upgrading.md)). Since the environment comes from the base, a pull request that fixes a broken one on the base branch runs with the broken one and can't pass: an `up` that fails only on the CI runner, one that writes a binding a new Proctor series refuses after a series move, or, on the pull request that moves the suite to a new series, the base's `proctor.yaml` itself, which names the old series (ENV-07 names the INT-22 finding that refuses it). When `verdict` is required, no pull request can then merge. To land the fix, run [`proctor ci approval`](#approval-from-github) in a job of its own, as the [cli suite](#a-cli-suite)'s `approval` job does, and give its `approved_head` to the run:

```sh
proctor run --authoritative --github-event --approved-head "$APPROVED" \
  --config proctor/proctor.yaml --environment-var "APP_IMAGE=$IMAGE" --environment-var "APP_BUILT_DIGEST=$BUILT" \
  --report "$RUNNER_TEMP/report.json"
```

When `--approved-head` names the head this run tests, the pull request head, or the tested commit in a merge group, Proctor takes the environment from the tested commit instead of the base (feature `run.base_environment_approved_head`): `environment` from its `proctor.yaml`, and the protected folder and each `protected_paths` entry from its Git objects, copied as above. The report's `trust.environment` is `approved_head`, and its text and the job summary say that the tested commit's scripts started the environment. Without `--approved-head` the base's environment runs, and so it does when `--approved-head` names another commit, which is refused anyway (exit 4, INT-23). Repository drivers come from the base either way ([In authoritative mode](repository-drivers.md#in-authoritative-mode)).

The protection holds because the environment files are protected: `proctor ci approval` names the head only once a code owner approved that head itself, an allowed actor added the label after its last push, or the head is in a merge group, which only pull requests that met the branch's rules join. So the scripts that run are the ones that run after the merge anyway. Review them as code that runs on the job's host as Proctor's user, with its Docker daemon and the `--environment-var` values, not as test configuration.

Two runs still take the base's environment:

- the push run on the default branch right after the fix merges, since `proctor ci approval` refuses a `push` event (MODE-07) and the run's base is then the commit before the merge, so it can fail once; the next push runs the fixed environment;
- a pull request's run before its approval, which fails as before, and passes once `approval` runs again after the approval, which a workflow that also runs on `pull_request_review` does by itself.

## First pull request

Authoritative mode takes some inputs from the base commit, never from the tested one, so the pull request that adds them can't pass on them. Before `verdict` can pass, the target branch must already hold:

- a CODEOWNERS file (`.github/CODEOWNERS`, `CODEOWNERS` or `docs/CODEOWNERS`) with an owner for the protected folder and each `protected_paths` entry. Proctor asks GitHub for its errors at the base, and with none there it exits 4 (INT-11), saying so; a protected file the change touches that no rule there gives an owner exits 4 (INT-25), so a pull request that adds a `protected_paths` entry needs its CODEOWNERS rule merged first; `protected_owners` is checked against the base's file too;
- each repository driver: its `command`, `image` and `operations` in the base's `proctor.yaml`, and its folder under `proctor/drivers/`. A driver the base doesn't have isn't started, and every scenario that uses it is NOT_RUN `driver_not_in_base` (exit 2);
- `environment` in the base's `proctor.yaml` and its scripts; without them the run exits 3 (ENV-07), unless `--approved-head` names the tested head, which takes them from the tested commit ([When the base's environment is broken](#when-the-bases-environment-is-broken)). That doesn't spare the first pull request a failing `verdict`, which CODEOWNERS (INT-11) still causes.

The workflow file can come in the same pull request, but the report then says `trust.workflow_changed: true`, and the job summary that the result isn't authoritative until that change is approved.

So adopt authoritative mode in two steps. First merge a pull request that adds CODEOWNERS, the environment and any repository drivers, before `verdict` is a required check: its own `verdict` fails with INT-11, so it merges on a code owner's review alone. Then require `verdict`; from the next pull request on, it can pass.

Without `protected_owners` in `proctor.yaml`, the run prints one `UNOWNED` line with the number of protected files, since it has no owners to check CODEOWNERS against; set it to list each protected file whose CODEOWNERS rule names none of them (OD-16).

## A cli suite

A suite whose cli commands run the project's own program, with no application image or Compose, uses the reference workflow's three jobs and an `approval` job; [`examples/github/proctor-cli.yml`](../../examples/github/proctor-cli.yml) is the workflow:

- **approval**, with only `contents: read` and `pull-requests: read`, checks out the tested commit with `persist-credentials: false`, runs nothing from it, and runs [`proctor ci approval`](#approval-from-github), whose `approved_head` it outputs: the pull request head once a code owner approved it, the tested commit in a merge group, or nothing. The workflow also runs on `pull_request_review`, so an approval or a dismissal starts it again.
- **build** builds the tested program from the tested commit, in a job of its own with only `contents: read`, and outputs its SHA-256.
- **verify** checks the downloaded program against that SHA-256, pulls the image the commands run in, pinned by digest, and runs Proctor, passing with `--environment-var` the release's `proctor-sandbox`, the image, the program's name, path and SHA-256 and a scratch folder to the base's `up` script ([`examples/github/cli-env/up.sh`](../../examples/github/cli-env/up.sh)), which gives the binding the release's [`proctor-sandbox`](../reference/drivers/programs.md#proctor-sandbox) as the wrapper, which runs whatever it is given only in a container: no network, a read-only root, every capability dropped, `no-new-privileges`, the runner's user, the checkout mounted read-only at its own path, the program's folder mounted read-only at its own path, one scratch folder writable (`$RUNNER_TEMP/work/<instance name>`, its own for each instance, which, as the first `--rw` folder, is also each command's `TMPDIR`, so a command that reads back what another wrote finds it), and none of the job's variables. The binding `up` writes names it, `drivers: { cli: { wrapper: [<dist>/proctor-sandbox, --image, <image>@sha256:<digest>, --ro, <checkout>, --ro, <program's folder>, --rw, <scratch folder>, --] } }` under the cli driver's name in `proctor.yaml`, so every command runs through it ([CLI checks](../reference/drivers/programs.md#cli-checks)), and names the program as the run's subject, `programs: { mytool: { path: <the downloaded file>, built_sha256: <the build's SHA-256> } }`; Proctor reads the file's SHA-256 before anything runs and refuses a mismatch (REP-11), and a cli command whose `program` is `mytool` runs that file, so the program's folder stays off `PATH`, where Proctor would refuse to find its own tools (MODE-09). A program that runs from an image built in the build job gives the image's digests as `image` instead. Proctor, a pinned release, runs on the host, with a `TMPDIR` of its own (`$RUNNER_TEMP/proctor-tmp`) and `--report` and `--received` outside every folder the wrapper mounts, since that is where it keeps the environment's scripts it runs on the host, its drivers' copies and the report, which an authoritative run refuses to share with the commands (exit 3, MODE-06), as it refuses a mount that holds `HOME` or Proctor's cache folder, or a writable one that holds a folder on `PATH`, and with `--approved-head`, the pull request head or, for a merge group, the tested commit, when `approval` said so.
- **verdict** is the reference workflow's: the required check, which accepts only a passing authoritative report for this commit and attempt whose cli commands ran in `proctor-sandbox`, since the verdict requires every proof proven, `sandbox` included ([The verdict](#the-verdict)).

The wrapper is what keeps the tested commit off the job's host. The driver passes it each command's program as the path it resolved, then the arguments, so the container must see every program at the same path: the checkout's files through its mount, the tested program through its folder's, and a system program such as `sh` in the image. It starts in the command's folder, which must be inside a mounted one, so a command can't use [`${instance.dir}`](environments.md#instance-names-and-folders), which is in Proctor's `TMPDIR`, with only the command's variables, `PATH`, `HOME` and `TMPDIR`; pass on with `--env NAME` any variable a command lists in `env` that the container needs. With `proctor-sandbox` from the same release as `proctor`, the report says `proof sandbox: proven` and what the container takes away; the verdict requires every proof proven, so a binding that loses the sandbox fails the check. Any other wrapper is `sandbox: unproven`, which the verdict rejects unless it is given `--allow-unproven sandbox`, and then the job alone vouches for what it isolates:

- **No command runs on the job's host.** Authoritative mode reads `proctor.yaml` and the specifications from the tested commit, so a pull request can change a command to anything, such as `sh -c …`. Proctor refuses a binding without a wrapper for each cli driver (MODE-06). Through the wrapper that runs in the container too, which sees only the read-only checkout, the program's folder and the scratch folder; on the host it could read the job's tokens from the environment of Proctor or the runner, which the same user can read under `/proc`, reach the network, and rewrite the verifier, the binding or the report. Proctor refuses a wrapper inside the checkout (MODE-01), checks its SHA-256 before every run, and names it with that SHA-256 in the report's `proof wrapper`.
- **Nothing the pull request changed runs before a code owner approves it.** The container is only as strong as Docker's isolation, so Proctor doesn't rely on it alone: while the tested commit makes any protected change, or changes a repository file that a cli command's `program` or fixed `args` name, protected or not, directly, joined to a one-letter option, as in `-fscripts/build.awk`, or through a symbolic link, an authoritative run starts no cli command and exits 4 (INT-23), listing each such file as `CLI FILE CHANGED`. So every command that starts, with the scripts under the protected folder, the specifications that choose its arguments and every file it names, is either the base's, reviewed when it merged, or one a code owner approved. Once a code owner approves, the run with `--approved-head` runs the tested commit's commands, and its report says `trust.cli_commands: approved`. Proctor can't check the approval itself, so `approval` must; an `--approved-head` naming any other commit than the tested head is refused (INT-23). What a command runs or reads without naming it, such as the application's source that `go run ./cmd/mytool` builds, isn't covered, which is what the wrapper is for. Authoritative mode runs the tested commit's environment scripts only under the same approval ([When the base's environment is broken](#when-the-bases-environment-is-broken)), and the binding's `programs` are only hashed.
- **The checkout is the tested commit.** The commands run in the checkout, so an authoritative run or its rehearsal starts none and exits 4 (INT-23) when the checkout's HEAD isn't the tested commit or its files differ from it. Check out the tested commit in `verify`, and have an earlier step write nothing into the checkout that a committed `.gitignore` doesn't list.
- **The verify job holds nothing worth taking.** It needs only `contents: read` and `id-token: write`, and no cloud role or other service may trust this workflow's OIDC tokens, since code in the job can request one for any audience. Keep it so even with the wrapper, since a mistake in the wrapper puts the commands back on the host.
- **A command doesn't outlive its deadline.** At the deadline the driver sends SIGTERM, SIGCONT and then SIGKILL to the wrapper's process group; `docker run` passes SIGTERM on to the container, but a container whose `docker run` was killed keeps running. `proctor-sandbox` removes it within a second or two then, so nothing a command started runs on; a wrapper of your own must do the same.

A command with `network: none` also runs the wrapper without network, which `docker` doesn't need, since it reaches Docker through its socket. On Ubuntu 24.04, AppArmor may refuse the unprivileged user namespaces that need, and the run then stops with CLI-06; `sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0` in a step before Proctor allows them for the rest of the job.

To check what the program wrote, read the scratch folder with the [fs driver](../reference/drivers/programs.md#file-checks), which runs on the host but reads only inside its roots and never follows a link the program left there, rather than with a cli command that runs a shell reader, which runs on the host too and follows any link it doesn't check for.

A suite whose commands belong inside the application's own container, such as a desktop application's, gives the binding [`container`](../reference/drivers/programs.md#commands-in-a-container) instead of a wrapper: the base's `up` starts the container and writes its name and Docker's socket into the binding, and every command runs in it, never on the job's host. The run goes ahead only when the driver's `proof sandbox` is `proven`, from what Docker reports about the container (MODE-06), so the verdict's check that every proof is proven holds as it does with `proctor-sandbox`; `approval` and INT-23 work as above. Read what the application wrote with the fs driver's [`container`](../reference/drivers/programs.md#files-in-a-container), which needs no mount.

`proctor-sandbox` gives a command no network, loopback included, so a program that calls a service, such as an HTTP API a simulator stands in for, runs as a one-shot job instead ([A program that calls an API](#a-program-that-calls-an-api)).

A suite with a cli driver beside an application image needs the same wrapper and `approval` job in [`examples/github/proctor.yml`](../../examples/github/proctor.yml), which has neither, since its suite has no cli driver.

The container's start counts in each step's `$.duration_ms`; see [CLI checks](../reference/drivers/programs.md#cli-checks). Proctor's own self-check ([`.github/workflows/proctor.yml`](../../.github/workflows/proctor.yml)) uses a verifier built from the base commit instead of a release, since the program it tests is Proctor, and the owner's `review-override` label as the approval.

## A suite with one-shot jobs

An application made of one-shot jobs, each scenario running a job once, as a nightly invoice run or an import does, uses the reference workflow ([`examples/github/proctor.yml`](../../examples/github/proctor.yml)) with the [compose driver](../reference/drivers/programs.md#compose-jobs) instead of cli commands, so it needs no `wrapper` and no `approval` job:

- **build** builds the job's image from the tested commit and outputs its ID, as for an application image.
- **verify** loads the image and runs `proctor run --authoritative`, passing the image and its ID with `--environment-var`. The base commit's `up` starts the project and writes the binding: the project, its Compose files from the base's copy outside the checkout, and `images.<service>: { built_digest: <the ID> }` for each job's service, after checking that the image it was given has that ID, as the reference `up.sh` checks the application image ([The environment from the base commit](#the-environment-from-the-base-commit)).
- **verdict** is the reference workflow's, which rejects a report whose jobs ran unpinned, since `proof pinned_image` is then unproven; add `--proof job_container` to reject one that no compose driver wrote too ([The verdict](#the-verdict)).

Proctor, not a command from the tested commit, makes the `docker` call, so nothing the pull request changes runs on the job's host: the tested commit chooses only the image's content, which the binding pins by ID, and the arguments its specifications pass, which reach only the container. The service the job runs, with its environment, networks and mounts, comes from the base commit's Compose files, and the driver refuses one that could reach the host, such as one that is privileged, mounts Docker's socket or a host folder, or shares the host's network (COMPOSE-03). So a pull request that changes the specifications or `proctor.yaml` runs its jobs before a code owner approves it, as an application image runs, without `--approved-head` (INT-23 covers only cli commands). A job's network reaches what the base's Compose files let it reach, as the application's services do. [Started jobs](../reference/drivers/programs.md#started-jobs) run the same way, and a job's [`outputs`](../reference/drivers/programs.md#job-outputs) are copied into the binding's `outputs_dir`, which the base's `up` names under the instance's folder, by the driver, not by a command of the tested commit.

### A program that calls an API

A command-line program that calls an HTTP API runs as a one-shot job, since `proctor-sandbox` gives it no network: the base's Compose files put a [simulator](../reference/drivers/fakes.md#simulators-in-containers) and the program's service on one network, and the job reaches the simulator by its service name. A program that sends plain HTTP only to loopback calls the simulator over HTTPS: the simulator serves TLS for its service name and `127.0.0.1` (`--tls-name`) and writes its CA (`--ca-out`), and the job trusts that file alone ([HTTP simulator](../reference/drivers/fakes.md#http-simulator)):

```yaml
# proctor/environments/compose.yaml in the base commit
services:
  api-sim:
    image: gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
    user: "${SIM_USER:?}"
    command: [/opt/proctor/proctor-sim, http, --file, /routes/api.yaml, --addr, "0.0.0.0:8443", --tls-name, "api-sim,127.0.0.1", --ca-out, /ca/ca.pem]
    volumes:
      - ${SIMS_DIR:?}/proctor-sim:/opt/proctor/proctor-sim:ro
      - ./sims:/routes:ro
      - ${PROCTOR_INSTANCE_DIR:?}/ca:/ca
    ports: ["127.0.0.1::8443"]
  mytool:
    image: ${TOOL_IMAGE:?}
    profiles: [jobs]
    environment:
      API_URL: https://api-sim:8443
      SSL_CERT_FILE: /ca/ca.pem
    volumes:
      - ${PROCTOR_INSTANCE_DIR:?}/ca/ca.pem:/ca/ca.pem:ro
```

- The base's `up` makes `$PROCTOR_INSTANCE_DIR/ca`, exports `SIMS_DIR` and `SIM_USER` as [Simulators in containers](../reference/drivers/fakes.md#simulators-in-containers) shows, starts `api-sim` with `docker compose up -d --wait api-sim`, and waits for `ca/ca.pem` before it writes the binding, since a job mounts the file as it starts. The job mounts the file, not its folder: the compose driver allows a read-only bind of a regular file and refuses one of a folder (COMPOSE-03).
- The binding gives the compose driver the project, the files and `values` for `SIMS_DIR`, `SIM_USER`, `PROCTOR_INSTANCE_DIR` and `TOOL_IMAGE`, with `images.mytool.built_digest` as for any job, and the fake driver `endpoint: "https://127.0.0.1:<the port docker compose port api-sim 8443 prints>"` with `ca_bundle` naming the same CA file, which is why `--tls-name` lists `127.0.0.1`.
- `SSL_CERT_FILE` serves Go and OpenSSL-based programs; Node.js takes `NODE_EXTRA_CA_CERTS`, and Python's `requests` `REQUESTS_CA_BUNDLE`. A program that trusts only the system's store can't be pointed at the simulator this way.

## Scenarios the trusted job can't run

An authoritative run runs every listed scenario, and nothing in the configuration or the specifications leaves one out, since the tested commit could then leave out what it breaks. Keep scenarios that need what the trusted job can't give, such as a program that starts containers through Docker, in a second suite: a folder of its own beside `proctor/`, such as `proctor-local/`, with its own `proctor.yaml`, manifest, specifications and environment scripts, which `-c proctor-local/proctor.yaml` names to `validate` and `run`. List the folder in the first suite's [`protected_paths`](../reference/configuration.md#configuration-keys), with a CODEOWNERS rule, so a change to it is a protected change that `proctor diff` lists and a code owner approves. Merge the CODEOWNERS rule first, in a pull request of its own, then add the entry and the folder: the run reads CODEOWNERS from the base commit, so one pull request that adds all three fails its own run (INT-25, [First pull request](#first-pull-request)).

The second suite's runs are local, in a job of their own: they show its scenarios pass, but no verdict accepts them, so they don't show that the pull request's code couldn't change the result.

A program that controls Docker, such as one that starts a container per session, breaks the trust this page rests on when it reaches the job host's Docker socket: whoever controls that daemon is root on the runner, so the pull request's code can read the job's tokens, the OIDC request token included, replace the verified `proctor` or rewrite the report, and make `verdict` pass. Taking the environment from the base doesn't help, since the base's environment itself hands the socket to the pull request's code, and Proctor's report can't tell. Where the program runs decides what's possible:

- **Commands the cli driver runs** that need Docker can't be authoritative; keep those scenarios in the second suite. [`proctor-sandbox`](../reference/drivers/programs.md#proctor-sandbox) refuses a mount that is a socket, holds a place where this user's Docker clients find a socket, or is named as Docker's socket or a folder that holds it. A cli `container` that mounts what the driver recognizes by its path as Docker's socket, or a folder that holds it, leaves the driver's `sandbox` proof unproven, so the run stops before the first scenario (MODE-06); a socket under another name, or in another folder, isn't recognized ([Commands in a container](../reference/drivers/programs.md#commands-in-a-container)). Neither check catches every socket, such as one a daemon serves from a folder neither knows, so give the commands none.
- **An application the other drivers reach** is root over every container on the daemon it controls, so it can make a database or fake there, or what the docker driver reads from that daemon, hold what the specifications expect, whatever the application did. Its result is authoritative only when the application runs alone on a daemon of its own, in a virtual machine on the runner that shares none of the host's folders or sockets, or on another machine the job reaches over the network, and everything a check reads runs elsewhere: the database, the fakes, and the containers the docker driver reads. Proctor's own Docker stays on the job's host: give the scripts the other daemon with `--environment-var DOCKER_HOST=…`, not by setting it for Proctor, whose repository drivers use Proctor's Docker variables ([The environment from the base commit](#the-environment-from-the-base-commit)). Proctor, its report and `verdict` run outside that machine, with no token of the job inside. Proctor can't check any of this, so in every other setup treat the result as non-authoritative.

## Deciding approval in the verdict

The reference workflow leaves approval to GitHub: code-owner review of the protected files is required, so `verdict` reads only whether the report passed. The cli example asks [`proctor ci approval`](#approval-from-github) only for `--approved-head`, since INT-23 keeps the tested commit's cli commands from starting until a code owner approves. A verdict that decides for itself whether a pull request needs approval, such as one that lets a label stand in for a review, must not take that from the report's `summary.protected_changes`: the report is written on the verify job's host, which code a [wrapper](#a-cli-suite) failed to contain could reach, so the report can say 0. Compute it in a job that runs nothing from the pull request, from the commits alone, with a pinned Proctor or one built from the base commit:

```sh
proctor diff --github-event --json | jq -e '.protected_changes == 0'
```

`proctor diff` reads only Git objects, starts no driver and runs nothing from the commits; `--github-event` compares the checked-out commit with the [event's base](#the-github-event). Check out with `persist-credentials: false` and `fetch-depth: 2`, so the test merge's parents are there (`0` for a merge group). GitHub's list of the pull request's changed files is another source, if the verdict matches it against the protected folder and `protected_paths` as Proctor does. Pass the count to the verdict as `proctor report verdict --protected-changes N`, which fails when the report's `summary.protected_changes` differs from it. `proctor ci approval` gives the count as `protected_changes` with the approval; Proctor's own workflow runs it in its `approval` job, built from the base commit, with the owner's `review-override` label.

The verdict still takes the report's `result` as the run's: with every cli command in the wrapper's container and INT-23 keeping unapproved changes from starting any, only code a code owner reviewed runs on the verify job's host, apart from what a command runs without naming it, and a forged report would need code that escaped the container. That is what the verdict trusts, with the checks Proctor made before the run.

## Approval from GitHub

```sh
proctor ci approval --label review-override --owner octocat > "$RUNNER_TEMP/approval.json"
```

`proctor ci approval` (feature `ci.approval`) decides in one step whether the pull request head is approved, for `run --approved-head` and for a verdict that decides approval itself. It reads the job's event as `run --github-event` does ([The GitHub event](#the-github-event)), counts the protected changes between the base and the checked-out commit from Git objects, as `proctor diff` does, and the files a cli command's `program` or fixed `args` name that the commit changes, protected or not, as INT-23 counts them ([A cli suite](#a-cli-suite)), and asks GitHub's API with `GITHUB_TOKEN`, whose job needs `contents: read` and `pull-requests: read`, and `actions: read` with `--label`. Nothing from the pull request runs: check out with `persist-credentials: false` and `fetch-depth: 2` (`0` for a merge group), and run a pinned Proctor or one built from the base commit. It prints one JSON object:

| Field | Meaning |
|---|---|
| `approved_head` | the commit to pass as `run --approved-head`, or `null` |
| `how` | `review`, `label` or `merge_group` |
| `by`, `at` | the logins that approved, and when the last approval that counts was given |
| `protected_changes` | the count, for `report verdict --protected-changes` |
| `suppression_files` | the files outside the protected paths that gain a lint, type-check or static-analysis suppression, which need approval as INT-26 does |
| `reason` | why `approved_head` is `null`, or why a merge group counts |

The head is approved:

- **by review** when every changed protected file, a moved file's old path included, or, when the tested commit changes none, every changed file a cli command names, has an approval of the head itself by a user its rule in the base commit's CODEOWNERS names, counting each reviewer's latest approval, change request or dismissal, so an approval of an earlier head, which a push makes stale, doesn't count. A job's token can't list a team's members, so a file a team owns counts when GitHub's own review decision for the head is `APPROVED` and the base branch's rules, which `GET /repos/{owner}/{repo}/rules/branches/{branch}` lists, have a pull request rule that requires code-owner review, at least one approval and dismissal of stale approvals, since only then does that decision mean a code owner approved this head. A setting that list doesn't show isn't counted, so give the branch a ruleset with that rule, or approve a team-owned file by a user's review or the label;
- **by label**, with `--label NAME`, when the pull request has the label and it was last added by an allowed actor, a `--owner LOGIN` or, without one, a user CODEOWNERS names for every file review would count, after the head was pushed: after this workflow's first run for the head since the pull request was opened (`pull_request.created_at` in the event) and since its last force push, which GitHub records, so a run for the same commit from an earlier push, in this pull request or another, doesn't count. GitHub records both times in whole seconds, and the run starts after the push, so a label added in the same second as that run could have come before the push and doesn't count. So a push makes the label stale: after each push, wait until the push's runs have started, then remove the label and add it again. The approval job reads the label when it asks GitHub, so a run whose approval job asked before that, and a re-run of its failed jobs alone, which keeps that job's answer, still stop a cli suite with INT-23: run the workflow on `pull_request` with `labeled` among its `types`, as Proctor's own does, or re-run all of its jobs. A repository with one owner, who can't approve their own pull request on GitHub, approves this way, as Proctor's own workflow does with `--label review-override`;
- **in a merge group**, as the tested commit, since only pull requests that met the branch's rules join one.

Every file that gains a suppression needs the same approval as a changed protected file, whether or not the commit changes one. A file a cli command names, or one that gains a suppression, that no rule in the base commit's CODEOWNERS gives an owner counts as owned by `proctor.yaml`'s owners, since `proctor.yaml` declares the command and the protected files. A file whose owners are only email addresses, which the token can't match to a reviewer, can't be approved by review; approve it with `--label` and `--owner`, and `reason` names it. A tested commit that makes no protected change, changes no file a cli command names and adds no suppression needs no approval: `approved_head` is `null` and `protected_changes` 0. It exits 0 once it has decided, approved or not; 2 when GitHub's API fails (INT-23), such as for a token without the permissions above, when the message asks to check them, or an API the job can't reach, when it names `GITHUB_API_URL`; 3 for a bad flag, such as a `-c` that isn't the clean path of `proctor.yaml` inside a folder of its own (MODE-01), a missing `GITHUB_TOKEN` or `GITHUB_REPOSITORY`, a `GITHUB_REPOSITORY` that isn't `owner/name`, an event other than `pull_request`, `pull_request_review` or `merge_group` (MODE-07), or a tested commit whose `proctor.yaml` this build doesn't run (INT-22, [Requirements](install.md#requirements)); and 4 when the checkout doesn't match the event (INT-09), the clone lacks a commit it needs (INT-08), or the tested commit's `proctor.yaml` can't be read, under the rule `validate` gives, such as INT-15, or its cli driver's policy can't (INT-23), so the files the commands name can't be compared. `GITHUB_API_URL` and `GITHUB_GRAPHQL_URL`, which GitHub sets, name the API.

## The GitHub event

A workflow needs the base to compare with, and in authoritative mode the pull request head, from the event that started it. Proctor reads them itself from `GITHUB_EVENT_NAME`, `GITHUB_EVENT_PATH` and `GITHUB_SHA`, so the workflow needs no script of its own:

- `proctor ci approval` decides whether the pull request head is approved ([Approval from GitHub](#approval-from-github));
- `proctor run --authoritative --github-event` and `proctor diff --github-event` take the commits from the event instead of `--pr-head` or `--base`, which they refuse beside it (exit 3, MODE-07).

| Event | Base | Checked |
|---|---|---|
| `pull_request`, `pull_request_review` | the first parent of GitHub's test merge, the checked-out commit | its second parent is the event's `pull_request.head.sha`, which the run takes as `--pr-head` |
| `merge_group` | `merge_group.base_sha` | `merge_group.head_sha` is `GITHUB_SHA`; the base is an ancestor of the checked-out commit and not that commit itself |
| `push` | `before` | `after` is `GITHUB_SHA`; the base is an ancestor of the checked-out commit and not that commit itself, so a force push is refused; a push that created the branch, whose `before` is all zeros, has none and is refused |

Every event also needs the checked-out commit, or `run --commit` or `diff --head`, to be `GITHUB_SHA`. An event other than these, such as `pull_request_target` or `workflow_dispatch`, an event file that is missing, a symbolic link, not one JSON object, or without the fields above, or a commit that isn't a full ID, exits 3 (MODE-07); a commit the clone doesn't have exits 4 (INT-08), and a second parent that isn't the pull request head, or a base that isn't an ancestor, exits 4 (INT-09). Check out with `fetch-depth: 2` for a pull request, so the test merge's parents are there, and `0` for a merge group or push.

The event file is a file on the job's host that any process of the runner's user can rewrite. Proctor trusts it only as far as nothing from the pull request has run on that host before it is read. The reference workflows read it before anything from the pull request runs there: `proctor run --github-event` reads it before it starts any driver, with the application and the cli commands only ever in containers. A step that runs the pull request's code on the host earlier, such as a build or a test, could point the base at the tested commit, so that no protected change shows; read the event before it, or in another job, and pass the commits on with `--pr-head` or `--base`. With the job's OIDC token, `run --authoritative --github-event` also checks that the token's `event_name` claim is `GITHUB_EVENT_NAME` (MODE-03). No claim names the base: a pull request's comes from the test merge's parents, which the run checks, but a merge group's `base_sha` and a push's `before` are as good as the file they are read from.

## The verdict

The required check's job runs one command, so every pipeline checks the report the same way:

```sh
proctor report verdict "$RUNNER_TEMP/report/report-$GITHUB_RUN_ATTEMPT.json" \
  --github --needs "$NEEDS" --proctor-version "$PROCTOR_VERSION"
```

with `NEEDS: ${{ toJSON(needs) }}` in the step's `env`. It accepts the report (exit 0) only when all of these hold, and otherwise prints every one that doesn't (exit 1), as `::error::` lines when `GITHUB_ACTIONS` is `true`:

- the report is a regular file, not a symbolic link, holding exactly one JSON object; a missing or unreadable report, or one that isn't one object, exits 3 with the reason;
- its `mode` is `authoritative`, or with `--mode local` `local`; a rehearsal never passes;
- in local mode, the run started its own instances: `instances.runs` lists at least one, each with `kept: false` and an `up` that passed. One with `kept: true` is one that `proctor env up` kept up and `run --reuse-instance` reused, which may be running code from before the commit (feature `report.verdict_fresh_instance`);
- in local mode, `provenance.worktree_dirty` is `false`, and `provenance.commit`, when the report has it, is a full commit ID: when the run started and again after its last scenario, HEAD was that commit and the working tree held its files, however Git was told to hide a difference, and beside them only files a committed `.gitignore` file ignores and what Git never lists, such as a named pipe or a file in a nested `.git` folder ([Provenance](../reference/reports.md#provenance)). That doesn't show that nothing else ran: the verdict can't see an edit made during the run and undone before its last scenario ended, or what an ignored file changes, such as an earlier build's output that `up` uses as it is, so check a fresh checkout in CI, which nothing else writes to;
- `result` is `passed` and `exit_code` 0, it isn't `aborted`, it has no `selection` (an `--only` or `--rerun-failed` run), it lists at least one scenario and every one is PASS, each entry an object with a non-empty `id` and `specification`, every entry or none naming an `instance`, a positive whole number that `instances.runs` lists when the report has it, and no entry repeating another for the same instance, it has a `summary` object whose `scenarios` is a number equal to how many different scenarios it lists, a placed file's counted once however many instances ran it, and it has no `violations`, `errors` or `summary.integrity_violations`: `violations` is there and is a list, `errors` is a list when present, and `summary.integrity_violations` is there, a list or null;
- nothing else in the report contradicts those passes: `summary.passed` is the number of scenarios, `failed`, `errors` and `not_run` are 0, `failed_ids` and `errored_ids` are empty lists, and each scenario lists its steps, every one PASS or a cleanup step that wasn't needed (NOT_RUN `cleanup_not_needed`), feature `report.verdict_contradictions`;
- in authoritative mode, `provenance.tested_commit` and `provenance.base` are full commit IDs and `ci_run_id` and `ci_run_attempt` are positive whole numbers, and `trust.workflow_identity` is a verified identity whose `sha`, `run_id` and `run_attempt` are those three;
- in authoritative mode, `provenance.config` names the configuration, and `provenance.inputs` gives every time limit and the state of each variable the run was given ([Inputs](../reference/reports.md#inputs)), feature `report.inputs`. The verdict checks that they are there, not whether a limit or a variable is right: compare them yourself when a result surprises you;
- in authoritative mode, `summary.protected_changes` is a whole number, 0 or more;
- in local mode, `unsettled_proof_files` is a whole number, 0 or more (feature `report.unsettled_proofs`);
- in authoritative mode, `trust.unowned_protected_changes` is present and empty: every protected file the change modifies, adds or removes has an owner in the base's CODEOWNERS (INT-25), feature `report.verdict_unowned_changes`;
- in authoritative mode, `trust.suppressions_added` is present, and when it lists a suppression, `trust.approved_head` is the head the report tested (INT-26), feature `int26.suppressions`;
- `provenance.proctor_version` names the Proctor that wrote it;
- it matches what each flag asks for: with `--commit` the commit it tested, so a local run in CI is tied to the commit the job checked out; in authoritative mode with `--github` this job's run and attempt; with `--proctor-version` the release the workflow pinned; with `--protected-changes` the count a trusted job found ([Deciding approval in the verdict](#deciding-approval-in-the-verdict)); and with `--needs`, GitHub's `needs` context, every job's result `success`, so a skipped or cancelled job fails it. [`report verdict`'s flags](../reference/cli.md#commands-and-flags) give each one's exact check;
- `drivers` is a list of at least one object, each with a `name` and its `proofs`, when present, a list of objects, and every proof a driver reports in `drivers[]` is `proven`, in both modes (feature `report.verdict_all_proofs`; `proctor run --report` names each unproven one on stderr when it passes, with the `--allow-unproven` the verdict would need, so you learn of it from the run): a cli run whose commands didn't run in [`proctor-sandbox`](../reference/drivers/programs.md#proctor-sandbox), compose jobs that ran an image the binding didn't pin ([A suite with one-shot jobs](#a-suite-with-one-shot-jobs)), or a postgres, mysql, mongodb, cassandra, redis or sqlite driver that couldn't prove it only reads fails it with no flag. `--allow-unproven NAME`, which can be repeated, lets a proof of that name be `unproven`, never `failed`, and `--allow-unproven DRIVER/NAME` only the one the driver `proctor.yaml` names `DRIVER` reports, for what nothing can prove in your setup: the docker and dynamodb drivers' `read_only`, which they always report unproven (`--allow-unproven containers/read_only`), or `sandbox` with a wrapper of your own. A proof name is lower-case letters, digits and `_` ([Messages](../reference/driver-protocol.md#messages));
- with `--proof NAME` or `DRIVER/NAME`, which can be repeated, at least one driver, or that driver, reports that proof, so a report from a run without it fails: `--proof job_container` rejects a report no compose driver wrote, even after an approved change to `proctor.yaml` removes the driver. A name given to both flags is refused (exit 3).

An accepted report prints one `ACCEPTED` line with the mode, the number of scenarios, Proctor's version and the commit, or `and it names no commit` for a local report without one. It ends with what the verdict relied on without checking (feature `report.verdict_relied_on`): when the report counts protected changes, that the verdict doesn't check that a code owner approved them, which the ruleset or [the workflow's own step](#deciding-approval-in-the-verdict) does, each unproven proof that `--allow-unproven` let through, as `cli/sandbox`, and, for a local report, how many [proof](../reference/proofs.md) files the manifest lists whose proofs the run didn't settle; run `proctor prove` as a step of its own. It leaves out what doesn't apply.

`--github` takes `--commit` from `GITHUB_SHA` and, in authoritative mode, requires the report's `provenance.ci_run_id` and `ci_run_attempt` to be `GITHUB_RUN_ID` and `GITHUB_RUN_ATTEMPT`, so the report comes from this job's run and attempt. A bad flag value exits 3. The verdict can only judge what the report says: whoever can write the report on the verify job's host can write one that passes, which is why that host must never run the pull request's code ([A cli suite](#a-cli-suite)). It judges one attempt, not the ones before it: a re-run that passes replaces a failure in the merge check ([What it doesn't guarantee](../security-model.md#what-it-doesnt-guarantee)).

When every job in `--needs` that didn't succeed was cancelled, the run was cut short rather than failed: the verdict prints one line instead of the list, `REJECTED: this run was cancelled before it finished (the jobs build and verify were cancelled), so it shows nothing; a newer run of the workflow, if one started, gives this commit's verdict (REP-13)`, as one `::error::` line when `GITHUB_ACTIONS` is `true`, doesn't read the report, and exits 1 (feature `report.verdict_cancelled`). A job that failed or was skipped beside them keeps the full list. A workflow with `concurrency` and `cancel-in-progress` that runs on `pull_request` with `labeled` among its `types` shows this for the first of the two runs a pull request opened with a label starts, since the second cancels it; the second's verdict is the one that counts.

## Signing the report

The verdict job reads the report in the same workflow run, and the merge check is what GitHub trusts, so the report needs no signature for that. Sign it when something outside the run reads it later, such as a release or deploy job that downloads the report and acts on its result: an unsigned file can be edited on the way. Proctor doesn't sign reports itself; GitHub's attestations do it. In the job that writes the report, give the job `id-token: write` and `attestations: write`, and add a step after `proctor run`:

```yaml
      - uses: actions/attest@<commit> # pin by commit, as every action
        with:
          subject-path: ${{ runner.temp }}/report/report-${{ github.run_attempt }}.json
```

Where the report is read, check it before using it:

```sh
gh attestation verify report.json -R <owner>/<repo> --deny-self-hosted-runners \
  --signer-workflow <owner>/<repo>/.github/workflows/proctor.yml
```

It exits non-zero unless the file is byte for byte one that workflow attested on a GitHub-hosted runner, so a reader that acts only after it passes, and then runs `proctor report verdict` on the same file, never acts on an edited report. The signature proves where the file came from, not that it passed: the verdict still decides that. Signing only helps where the verification runs; a report attested and never verified is no safer than one never signed.

## Rehearsing a run

`proctor run --authoritative --rehearse` runs an authoritative run on your machine, so a failure only this mode finds, such as CLI-04 on the tested commit, a refused binding or subject (MODE-01, MODE-06, REP-11), a change that needs `--approved-head` (INT-23), a fake driver of a simulator mode without its `file` (SIM-01), a repository driver the base doesn't have, or a protected change, shows before the first pull request does:

```sh
IMAGE=myapp:rehearsal
git archive HEAD | docker build --tag "$IMAGE" -
BUILT=$(docker image inspect --format '{{.Id}}' "$IMAGE")
proctor run --authoritative --rehearse --base main \
  --environment-var "APP_IMAGE=$IMAGE" --environment-var "APP_BUILT_DIGEST=$BUILT" \
  --report /tmp/report.json
```

Commit first, and build the image from that commit, as `git archive` does here and the build job does in CI. Proctor reads the specifications from the tested commit and compares only the image's digests, so an image built from the working tree would test changes the commit doesn't hold.

It takes the flags the workflow passes, `--environment-var` and `--instances` included, runs every check above and then the scenarios, and skips only what GitHub alone can answer: the job's OIDC identity (MODE-03), with it whether the workflow changed (MODE-04), and GitHub's CODEOWNERS check (INT-11). OD-16 still reads the base's CODEOWNERS file. A rehearsal is never authoritative:

- its header and `RESULT` line say `rehearsal, non-authoritative`, and it lists each skipped check as `SKIPPED`;
- its report has `mode: rehearsal`, `trust.reason`, the skipped checks in `trust.skipped`, and `skipped` for `trust.workflow_identity` and `trust.workflow_changed`, so a verdict that accepts only `mode: authoritative` with a verified identity, as the reference ones do, refuses it;
- it writes no job summary, and is refused when `CI` or `GITHUB_ACTIONS` is set (exit 3), so a CI job can't run it in place of the authoritative run.

Its exit codes are an authoritative run's.

On macOS, Docker Desktop's file sharing hides Linux file ownership and modes, so a rehearsal there can't catch a container that fails to read a folder of the [copied environment](#the-environment-from-the-base-commit) for lack of permission. To check that, rehearse on Linux, or inside a Linux container that reaches Docker through its socket and runs with the CI runner's uid and gid, with the repository and `TMPDIR`, which holds the copy, on a path the daemon sees with real modes, such as a named volume mounted at its own `/var/lib/docker/volumes/<name>/_data` path.

## The OIDC token

- The OIDC token must have audience `proctor` and be signed with RS256 by a key of at least 2048 bits, with 60 s of clock skew allowed; a missing token, one that doesn't verify, and one naming another commit, repository, run or attempt exit 4 (MODE-03).
