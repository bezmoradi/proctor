# Installation

```sh
curl -fsSL https://github.com/bezmoradi/proctor/releases/latest/download/install.sh | sh
```

The script:

- runs on linux and darwin, amd64 and arm64, and stops with one line on anything else, or when `curl`, `tar`, `git`, or `sha256sum` or `shasum` is missing; it needs no Go;
- downloads the release's archive for your platform, checks it against the SHA-256 written into the script and against the archive's own `SHA256SUMS`, and checks that its `proctor version` prints the release's version;
- installs `proctor`, its drivers, the [simulators](../concepts.md#drivers-fakes-and-simulators), [`proctor-sandbox`](../reference/drivers/programs.md#proctor-sandbox) and [`proctor-spy`](../reference/drivers/fakes.md#programs-the-application-starts) together into one folder, `~/.local/bin` by default, without sudo, since `proctor` refuses a driver whose checksum it doesn't hold (INT-17);
- changes nothing in the folder when a download or check fails.

`latest` is the newest published release that isn't a prerelease; `releases/download/v<version>/install.sh` installs that version.

## Git

Proctor reads your repository with the `git` on `PATH` and needs Git 2.41 or newer. Every command that reads a repository refuses an older one, or one whose version it can't read, before it starts (exit 3), such as `proctor validate: /usr/bin/git is Git 2.39.5, and Proctor needs Git 2.41 or newer; install it in a folder on PATH, before any other git`. An older Git can't read a commit's Git attributes, which the checks for INT-14 and `provenance.worktree_dirty` need, and one before 2.32 also reads your own Git settings, which can hide a file from INT-05.

Debian 12, Ubuntu 22.04 and the Git of older Xcode versions are below it: use Debian 13 or Ubuntu 24.04, or install a newer Git, such as from the `git-core` PPA on Ubuntu or Homebrew on macOS. For a `proctor` in a container, it is the image's Git that counts.

## Install somewhere else

Set `PROCTOR_INSTALL_DIR` to the folder:

```sh
curl -fsSL https://github.com/bezmoradi/proctor/releases/latest/download/install.sh | PROCTOR_INSTALL_DIR="$HOME/tools/proctor" sh
```

## Update

Run the same command again: it replaces `proctor`, its drivers, the simulators, `proctor-sandbox` and `proctor-spy`, and leaves other files in the folder alone. If you installed [the skill for coding agents](agents.md#the-skill), run `proctor skill install` again, so it matches the new release. `validate`, `diff` and a local `run` say when a newer release exists, and print the command that updates the programs in the folder `proctor` runs from.

When the newer release is of a later series than the `requires.proctor` of the `proctor.yaml` the command read (`-c`, in the folder `-r` names), it refuses those specifications until they are moved ([Requirements](#requirements)), so the notice says so instead: it names the series they are written for and the notes of each release in between, whose "Breaking changes" section lists the edits they need, as [Upgrading](upgrading.md) does for every series, and says to set `requires.proctor` to the new series before running the command. A newer release of the series the specifications name is announced as a plain update, and one of an earlier series than theirs, which a development build can see, isn't announced.

Set `PROCTOR_NO_UPDATE_CHECK=1` to turn the check off; it is also off when `CI` or `GITHUB_ACTIONS` is set, and in authoritative mode. It asks `api.github.com` for the latest release and sends only `proctor/<version>` as the User-Agent (see [Privacy](../security-model.md#privacy)).

It asks at most once a day. When it asks, it records the time, and then the answer, in `proctor/update-check.json` in your cache folder (`~/Library/Caches` on macOS, `$XDG_CACHE_HOME` or else `~/.cache` on Linux), and every command for the next 24 hours reads the file instead of asking, so `proctor validate && proctor run` waits for GitHub once at most. A question GitHub doesn't answer within 2 seconds of the command's start also counts, and the command then tells of the newer release the file named before, if any. Delete the file to ask again at once. Proctor neither reads nor writes the file when it is a symbolic link or not a regular file, or when it or its folder belongs to another user: it says so after the command, and asks GitHub every time until the file is removed or the check is off.

## Check the script first

With a signed-in `gh`:

```sh
curl -fsSLO https://github.com/bezmoradi/proctor/releases/latest/download/install.sh
gh attestation verify install.sh -R bezmoradi/proctor --deny-self-hosted-runners \
  --signer-workflow bezmoradi/proctor/.github/workflows/release.yml
sh install.sh
```

## Other ways to install

Download an archive yourself: each release has one per platform and a `SHA256SUMS`. Check its checksum and its signed provenance, then the files inside:

```sh
VERSION=<version> OS=linux ARCH=amd64; name="proctor-$VERSION-$OS-$ARCH"
curl -fsSLO "https://github.com/bezmoradi/proctor/releases/download/v$VERSION/$name.tar.gz"
curl -fsSLO "https://github.com/bezmoradi/proctor/releases/download/v$VERSION/SHA256SUMS"
grep " $name.tar.gz\$" SHA256SUMS | shasum -a 256 -c -
gh attestation verify "$name.tar.gz" -R bezmoradi/proctor --deny-self-hosted-runners \
  --signer-workflow bezmoradi/proctor/.github/workflows/release.yml --source-ref "refs/tags/v$VERSION"
tar -xzf "$name.tar.gz" && (cd "$name" && shasum -a 256 -c SHA256SUMS)
```

The release workflow attests every file it publishes, `SHA256SUMS`, `install.sh` and the NOTICES file included, and runs only on GitHub-hosted runners, so `--deny-self-hosted-runners` holds for each. Archive names carry the version, so a script that wants the newest release asks for its tag first, or uses `releases/latest/download/install.sh`. In CI, see [In CI](#in-ci). `proctor version --features` lists the features a build has, each with the release that brought it, and `validate` names the lowest release with every feature your specifications use (see [Requirements](#requirements)).

Keep `proctor` and its `proctor-driver-*` programs in one folder: `proctor` refuses a driver whose checksum it doesn't hold (exit 4, INT-17); a driver kept in your repository is pinned in `proctor.yaml` instead (see [Repository drivers](repository-drivers.md)).

To build from source, see [Development](../development.md).

## In CI

In GitHub Actions, the `setup-proctor` action installs a release for the runner's platform (linux or darwin, amd64 or arm64) into a new folder under `RUNNER_TEMP`, puts the folder on `PATH` for the later steps, and gives it as the `bin` output. Pin it by commit, like any action:

```yaml
- id: proctor
  uses: bezmoradi/proctor/actions/setup-proctor@<commit>
  with:
    version: "<series>"
- run: proctor validate
```

It installs nothing unless every check passes:

- the archive and the release's `SHA256SUMS` each have an attestation signed by Proctor's release workflow for the release's tag on a GitHub-hosted runner (`gh attestation verify` with `--signer-workflow bezmoradi/proctor/.github/workflows/release.yml`, `--source-ref refs/tags/v<version>` and `--deny-self-hosted-runners`);
- the archive matches its one line in `SHA256SUMS`, and `sha256` when given;
- the archive holds one folder of files, each listed once in the folder's own `SHA256SUMS` and matching it, with `proctor` and its drivers;
- `proctor version` prints the release's version.

| Input | Default | Meaning |
|---|---|---|
| `version` | `latest` | Without the `v`: `latest`, the newest published release that isn't a prerelease; a release series `MAJOR.MINOR`, such as `"0.8"`, the newest published release of that series that isn't a prerelease, by patch number (0.8.10 after 0.8.9); or a release's version, such as `0.8.1`. A prerelease isn't accepted. |
| `sha256` | none | The SHA-256 of the archive for the runner's platform, from the release's `SHA256SUMS`. Needs `version` to be that release's version, not `latest` or a series. |
| `install-dir` | a new folder under `RUNNER_TEMP` | A folder that doesn't exist yet or is empty, so no other program sits beside the drivers; a relative path is from the workspace. Keep it outside the checkout. |

Its outputs are `version`, the release it installed (`0.8.1`), `tag` (`v0.8.1`) and `bin`, the folder. It needs `bash`, `gh`, `curl` and `tar`, which GitHub-hosted runners have, and uses only the job's token, which needs no permissions, since the release and its attestations are public.

Give `version` the series your `requires.proctor` names, such as `"0.32"`, in quotes as there, since YAML reads `0.10` unquoted as the number 0.1, and move both together in the change that moves the specifications ([Requirements](#requirements)). Each job then installs the newest patch of that series, which reads the same specifications, and never a release of another series, which refuses them (INT-22): `latest` breaks the suite the day a new series ships, and a release's version needs a change for every patch.

The strictest pin is a release's version of that series with `sha256`, as the [reference workflows](../../examples/github/README.md) use for their required check: a new release then can't change the verdict on an unchanged commit, the upgrade is a reviewed change, and the pin still holds if a tag were ever moved. With a series or `latest`, each job asks for the newest release when it starts, so a release published during a run can give its jobs different versions; a later step that needs the version, such as `proctor report verdict --proctor-version`, takes the `version` output, not the input.

Elsewhere, download and check an archive as [Other ways to install](#other-ways-to-install) shows.

## Requirements

`proctor.yaml` names the release series its specifications are written for, and can name the lowest release of it that runs them, so a Proctor that would read them differently is refused before it reads them:

```yaml
requires:
  proctor: "<series>"
```

`<series>` is a release's major and minor version, as `proctor version` begins, in quotes: `"0.32"` covers 0.32.0 and every later 0.32 patch. A release's version, such as `"0.32.2"`, names the same series from that release on: 0.32.2 and later 0.32 patches run the specifications, and 0.32.0 and 0.32.1 refuse them. Before 1.0, any minor release can change which keys a specification takes or what one means, so a release reads only specifications of its own series, and a patch release changes nothing a specification relies on but can add a feature. Every command that reads the configuration checks `requires` first and exits 3 (INT-22) when:

- `proctor` is neither a series nor a release's version, such as `">=0.7.0"`;
- `requires` has no `proctor`;
- this build is of another series, or of the same series but older than the release `proctor` names. The message names what the specifications are written for, this build's version, the command that installs that release, and for another series the notes of each release in between, whose "Breaking changes" section lists each change with the edit a specification needs; nothing else is checked then. The command installs the release `proctor` names, or a series' first release, such as `curl -fsSL https://github.com/bezmoradi/proctor/releases/download/v0.9.0/install.sh | sh`; a later patch that [the releases page](https://github.com/bezmoradi/proctor/releases) lists installs the same way, with its version in the path;
- the specifications use a feature that came in a release later than the one `proctor` names. Each finding names the feature, where it's used and the release that brought it, or says no release has it yet, and the output ends with the `requires` block to set; `--json` gives its value as `report.requires_proctor`, and `requires_proctor` in an authoritative report. An authoritative run refused before it starts the drivers misses a use only a driver's fact schema shows (Partly in [Features](../reference/features.md)); `validate` finds it.

`diff` and `ci approval` check the first three on the head's or working tree's `proctor.yaml` only, and refuse one that doesn't parse: the base's can be of an older series, in a pull request that moves the suite to a new one. They don't read the specifications for features, which `validate` and `run` do.

To move a suite to a newer series, make the edits [Upgrading](upgrading.md) lists for each series from the one after the suite's to the new one, then set `proctor` to the new series.

Each feature records the release that brought it, which `proctor version --features` prints beside its name. Validation finds only the uses the specification set shows, and [Features](../reference/features.md) says for each feature whether it does; for one it doesn't find, such as a check Proctor makes, a flag or a binding key, name a release that has it by hand. Besides `proctor.yaml`, the manifest and the specifications, it reads:

- the `environment` scripts, and every `.sh` or `.bash` file under `proctor/` they name, again and again up to 64 files, for `PROCTOR_SHARED_DIR`, `PROCTOR_RUN_DIR`, `PROCTOR_CHECKOUT` and the programs `proctor-spy` and `proctor-sim` and the variable `PROCTOR_SPY_FILE`. A name in a comment counts too. It doesn't see a script reached any other way, such as through a variable or from a Compose file, or a simulator's flags, such as `proctor-sim http --proxy`;
- a fake's `mode`: a simulator mode counts as using `sim.modes`, and modes `custom` and `spy` as using `fake.file`, mode `spy` also `spy.jsonl`.

`validate --json` gives the lowest release with every feature the specifications use as `report.lowest_release`. Without `requires`, nothing is refused, and a `validate` that finds nothing else wrong ends with a note, the block to add, and that lowest release with the feature that sets it. The block names the lowest release with every feature used, or this build's series when that release is of an earlier series, since a project names the series it is written for; `"0.32"` when the newest feature used came in 0.32.0, `"0.32.2"` when one came in 0.32.2. `report.requires_proctor` gives the value with `--json`. `proctor init` writes `requires` the same way.

A development build, whose version names commits after a release, such as `0.9.0-26-g4c1e2f3` (ending in `-dirty-` and a hash with uncommitted changes), counts as the next release of either series: it runs specifications written for its release's series up to the next patch (`0.9` up to `"0.9.1"`) and for the next series' first release (`"0.10"`). The block it suggests, and `proctor init` writes, names the lowest release with every feature used, as a release does, so it is one that exists. When the specifications use a feature no release has yet, a line says which, and the block names the release the feature is labelled for if this build runs specifications written for it, such as `"0.9.1"` after 0.9.0, or else the next series. Unless the block already names the next series, a last line says to use it, such as `"0.10"`, if the specifications rely on a change made since the release the build follows, since a removed key or a changed meaning shows in no feature. A build from a clone without Proctor's release tags, whose version starts with `0.0.0-`, doesn't know its series and refuses every `proctor`; run `git fetch --tags` and build it again. Its note and `proctor init` leave `proctor` out and say so. A development build's `proctor init` prints one line naming the series it wrote.
