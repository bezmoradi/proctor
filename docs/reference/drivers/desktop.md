# Desktop checks

The `desktop` driver works a native application the way a person does, in an X11 session inside a container: it presses and holds keys, types, plays a sound into a virtual microphone, reads and writes the clipboard, finds a window, and reads a window's text through AT-SPI, the accessibility interface GTK, Qt and other toolkits expose. It reaches the session through the binding's `wrapper`, such as `docker exec -i <container>`, and keeps one session open for the whole run, so a step costs a round trip over that session, about 10 ms, instead of a `docker exec` of its own, which takes 100 ms to several seconds on a loaded machine. Starting the application, reading its output and stopping it are the cli driver's [processes](programs.md#processes), through a cli `wrapper` that runs the command in the container, such as through `docker exec -i <container>` when the container mounts the program at the path the cli driver checks. `docker exec` doesn't pass SIGTERM on or stop the program when it is stopped itself, so such a wrapper must stop what it started in the container, as [CLI checks](programs.md#cli-checks) says. Files it writes are the [fs driver's](programs.md#file-checks).

```yaml
# proctor/proctor.yaml
drivers:
  desktop:
    official: desktop
    policy:
      windows:
        editor: { title: Notes, class: notes }
```

```yaml
# the binding
drivers:
  desktop:
    wrapper: [/usr/bin/docker, exec, -i, notes-desktop]
```

```yaml
# a scenario's steps
- id: type
  do: desktop.type
  with: { window: editor, text: "note ${run.id}" }
  expect: { equal: { $.window: editor } }
- id: shown
  do: desktop.text
  with: { window: editor }
  expect:
    equal: { $.found: true, $.focused.text: "note ${run.id}" }
- id: dictate
  do: desktop.keys
  timeout: 10s
  with:
    window: editor
    keys: [{ down: ctrl+shift }, { wait_ms: 1500 }, { up: ctrl+shift }]
    audio: { file: sounds/speech.wav, start_ms: 100 }
  expect:
    equal: { $.audio_finished: true }
# ... and a later step that reads what the dictation typed (EXE-07)
```

## The desktop image

[`drivers/desktop/image/`](../../../drivers/desktop/image/Dockerfile) is the recipe of an image to build the application's on. Build it from the release you run, 0.8.0 or later, the first with the desktop driver (a release's `proctor version` prints its version, such as `0.8.0`), then install the application on top of it:

```sh
VERSION=$(proctor version)
docker build -t proctor-desktop "https://github.com/bezmoradi/proctor.git#v$VERSION:drivers/desktop/image"
```

```dockerfile
FROM proctor-desktop
USER root
RUN apt-get update && apt-get install -y --no-install-recommends notes && rm -rf /var/lib/apt/lists/*
USER desktop
```

- It is Debian 12 with Xvfb, xdotool, xclip, PulseAudio, a session D-Bus with AT-SPI, and Python 3 with python3-xlib and the AT-SPI bindings, which the driver's helper uses. It runs as the user `desktop`, with uid and gid 1000 unless the build arguments `DESKTOP_UID` and `DESKTOP_GID` say otherwise. Give it your own ids when the application writes files you read or remove on the host, such as into a bind-mounted folder an [fs root](programs.md#file-checks) names, so on Linux they are yours and not uid 1000's:

  ```sh
  docker build -t proctor-desktop --build-arg DESKTOP_UID="$(id -u)" --build-arg DESKTOP_GID="$(id -g)" \
    "https://github.com/bezmoradi/proctor.git#v$VERSION:drivers/desktop/image"
  ```

  A `DESKTOP_GID` that a group of the image already has, such as 20 (`dialout`, the gid of a macOS user's `staff`), makes `desktop` a member of that group; any other makes a group `desktop` with it. A `DESKTOP_UID` the image already uses, such as 0, fails the build. The user keeps its name and home folder whatever its ids, so an image built on it still switches back with `USER desktop`.
- Its entry point runs under tini, which reaps the processes the session leaves, such as the `xclip` that held an earlier clipboard text, and starts the X server on `DISPLAY=:99` at `PROCTOR_DESKTOP_SCREEN` (`1280x800x24`), the session bus at `DBUS_SESSION_BUS_ADDRESS`, and PulseAudio with two null sinks: `proctor_mic`, the virtual microphone, whose monitor is the default source `proctor_mic_source`, so an application that records from the default source hears what the driver plays, and `proctor_speaker`, the default sink. It writes `/tmp/proctor-desktop/ready` once all three answer, then runs the image's command (`sleep infinity` by default), such as the application. A container stopped and started again, as `docker restart` or Compose's `stop` and `up` do, starts a new session: the entry point first removes the X server's lock and socket, the session bus's socket and PulseAudio's runtime folder that the earlier session left (feature `desktop.image_restart`).
- There is no window manager: a window gets the keyboard when a step names it in `window`, and the window keeps the size and place the application gives it.
- GTK 3 applications expose their text through AT-SPI without more setup. A Qt application needs `QT_LINUX_ACCESSIBILITY_ALWAYS_ON=1` in its environment, and Chromium and Electron need `--force-renderer-accessibility`; without it, `desktop.text` finds the window with `found: false`.
- An image of your own works too when it has these programs and modules, sets the same variables and reaps orphaned processes, such as with `docker run --init`: the driver sends its helper with each session, so the image holds none of the driver's code, and an image built from an earlier release's recipe keeps working.

## The binding and the session

- `wrapper: [<absolute path>, <args>...]` is required: the program that reaches the session, then its arguments, such as `[/usr/bin/docker, exec, -i, notes-desktop]`. The driver starts it once with `python3 -u -c` and a short loader after the arguments, and sends its helper, sha256 in `proof helper`, over the wrapper's stdin, so the wrapper must pass stdin and stdout through unchanged, as `docker exec -i` does (without `-t`). The wrapper must be a clean absolute path to an executable regular file, not looked up on `PATH`, with at most 64 arguments, and outside the repository's unprotected tree, since it runs on Proctor's machine (exit 3, DESKTOP-04); in authoritative mode it must be outside the checkout altogether (MODE-01). It runs with only `PATH`, `HOME` and `TMPDIR`, so `docker` finds its context in `HOME`; give a wrapper script for anything else, such as `DOCKER_HOST`. The driver hashes it when it starts and each time it starts a session, and `proof wrapper` names it with its arguments and SHA-256; a wrapper whose SHA-256 changed makes the step ERROR `invalid_request` (DESKTOP-04).
- `audio_sink`, optional, is the PulseAudio sink that feeds the virtual microphone, `proctor_mic` by default. No key may end in `_env`, since the driver takes no secret from the binding (DESKTOP-04), and Proctor sets `repository`, as for the cli driver.
- The session starts when Proctor waits for the driver to be ready, which it is once the helper answers and the X display and xdotool work; its detail names what is missing, such as xclip or AT-SPI, whose steps then fail. A session that can't start, such as through `docker exec` to a container that isn't running, keeps the driver not ready, and the message quotes what the wrapper wrote, such as `No such container: notes-desktop` (DESKTOP-05). Each [instance](../../guides/parallel-instances.md) has its own driver and so its own session, through its own binding's wrapper.
- A session that ended, such as when the container restarted, is started again by the next step, and so is one the driver ended because the helper didn't answer by a step's deadline (ERROR `timeout`, DESKTOP-05). The helper stops what it runs at the step's deadline itself, so a step that overruns, such as a sound longer than the step's `timeout`, is ERROR `timeout` and the session goes on.

## Desktop operations

- A display that no longer answers, such as when the X server ended, makes every step but `desktop.audio` ERROR `unreachable`, never a window that isn't found or an empty clipboard (feature `desktop.display_lost`).
- A step names a window by an alias of the policy's `windows`, each with at least one of `title` (the whole title), `title_prefix` and `class` (the instance or class name of `WM_CLASS`), all of which a window must match. Only windows that are showing match. `desktop.keys` and `desktop.type` with `window` give that window the keyboard first, and refuse to send anything when no window or more than one matches (ERROR `query_error`); without `window` they go to whichever window has it. A window written through `${...}` is refused (DESKTOP-01), and so are an alias the policy doesn't have and one no step uses (DESKTOP-02).
- `desktop.keys` (act): `keys`, a list of 1 to 64 entries, each exactly one of `press` (press and release), `down`, `up` and `wait_ms` (1 to 60,000); a key is an X keysym name, such as `Return`, `BackSpace`, `F5`, `a` or `Control_R`, or `ctrl`, `control`, `shift`, `alt`, `meta` or `super` for the left-hand key, or a combination joined with `+`, such as `ctrl+shift+a`, written as a value. A modifier is pressed as exactly the key it names, so `Control_R` holds Right Ctrl alone. A name that isn't a keysym in the session, such as a misspelt one or a keycode such as `105`, and a modifier the session's keymap has only on a shifted level of another key, so that no key holds it alone, such as `Meta_L` (`meta`), `Meta_R` and `Hyper_L` in Xvfb's default keymap, make the step ERROR `invalid_request` before any key is pressed (DESKTOP-01). Every `down` needs a later `up` of the same keys, and an `up` an earlier `down`, so no key stays held after the step; the waits add up to at most 60 s (DESKTOP-01). The whole chain runs as one xdotool command in the session, so a hold lasts what its waits say, however long a step takes to reach the session. `audio`, optional, plays `file` into the virtual microphone `start_ms` (0 by default) after the chain starts, such as speech while a push-to-talk key is held, and stops it when the chain ends; `start_ms` must be below the chain's waits (DESKTOP-01). Fact `keys` (the number of entries), `window`, `duration_ms` (how long the chain ran in the session), and with `audio` also `audio_started_ms`, `audio_ms` (how long the sound played) and `audio_finished` (whether it played to its end before the chain ended). A step whose deadline comes before the chain's waits plus 500 ms is ERROR `timeout` at once, pressing nothing, and says the `timeout` it needs; a chain stopped at the deadline has its held keys released, and the message names any the driver couldn't release. A keymap the session changed since the last step, such as with `setxkbmap`, is read again before the keys are pressed (feature `desktop.keymap_followed`).
- `desktop.type` (act): `text` (1 to 10,000 characters), `window`, and `delay_ms` between characters (0 to 1,000, 12 by default). Fact `chars`, `window` and `duration_ms`. `text` takes a [declared secret](../specifications.md#where-a-secret-may-stand), such as a password, which reaches the driver in the clear and appears in no fact, summary or excerpt: the request excerpt says only how many characters it typed.
- `desktop.audio` (act): plays `file` into the virtual microphone and returns when it has played. Fact `file`, `sound_ms` (the sound's length from its header) and `duration_ms`. A sound, here and in `desktop.keys`, is a WAV file inside `proctor/`, named relative to it and ending in `.wav` (DESKTOP-01), of at most 8 MiB, which Proctor reads and hashes before the run as it does an http `body_file` (INT-13); one without a RIFF WAVE header is ERROR `invalid_request` when the step runs.
- `desktop.clipboard` (observe): `selection`, `clipboard` (the default) or `primary`. Fact `selection`, `text` (cut at 1 MiB, with `text_truncated`, always at a whole character), `empty`, and `owned`, false when no program holds the selection or it offers no text. It asks for `UTF8_STRING`, or for `STRING`, which is Latin-1, when the owner offers only that; text that isn't valid UTF-8 is ERROR `query_error`.
- `desktop.set_clipboard` (act): `text` (at most 1 MiB, which may be empty) and `selection`; fact `selection` and `chars`. It replaces what the selection held, such as what the application copied, so it is destructive on a fixed target, and needs an earlier `desktop.clipboard` read of the same selection that guards it (EXE-09). `text` takes a declared secret, as `desktop.type`'s does.
- `desktop.window` (observe): `window`. Fact `window`, `found`, `count` (how many showing windows match) and, for the first match, `title`, `class`, `instance`, `x`, `y`, `width`, `height` and `focused`, whether it or a window inside it has the keyboard.
- `desktop.text` (observe): `window`. It finds the window as `desktop.window` does, failing when none or several match (ERROR `query_error`), then the application's frame with that title on the AT-SPI bus, from the window's process when the window names it, preferring one that is showing, and walks the frame's accessible tree, up to 64 levels deep, until 2,000 nodes or 4 MiB of text in UTF-8, with each node's text cut at 65,536 characters and marked `text_truncated`. Fact `window`, `found` (false when no such frame is on the bus, such as an application whose accessibility is off; two showing windows of an application with the same title are ERROR `query_error`, since the bus tells them apart only by title, so give each its own), `title`, `nodes`, each with `role` (such as `text`, `label` or `push button`), `name`, `text` and `text_truncated` for a node with text, such as an entry's content or a label's, and `focused`, `editable`, `checked` and `showing`; `text`, the showing nodes' texts joined with line feeds, with `text_truncated` when one of them was cut or the walk stopped early; `focused`, the node that has the keyboard, or `null` when the window isn't active or no node has it; and `overflow`, with `overflow_reason`, when the walk stopped before the end of the tree or couldn't read a node, its text included, or get a child, which it then leaves out with what it holds, so claims on `$.nodes` but `any` and `present` fail, and the joined `text` is marked `text_truncated`. When the tree is incomplete and no node the walk read has the keyboard, the driver looks for it, in an active window, through the nodes past where the walk stopped, reading only their state; the step fails (ERROR `query_error`) when a node it must look at can't be read, or when it found no focused node but the walk had left out nodes it couldn't read, and (ERROR `timeout`) when the search doesn't finish before the step's deadline, rather than answer `null`; such a step fails whatever it claims. Match a node with `any`, such as `any: { $.nodes: { role: label, text: "Saved" } }`.
- Targets: `desktop.keys` and `desktop.type` with `window` act on `display/window/<alias>`, and `desktop.keys` also on `display/clipboard` and `display/primary`, since a key such as Ctrl+C can copy; without `window`, and for `desktop.audio`, on `display`, the whole session, since what they change can show anywhere. `desktop.window` and `desktop.text` read `display/window/<alias>`, and `desktop.clipboard` and `desktop.set_clipboard` `display/clipboard` or `display/primary`. So a read of the window, or of any window or selection after an act on `display`, is the act's state check (EXE-07); an effect that shows elsewhere, such as in the application's output, needs a [relation](../specifications.md#state-checks-across-drivers). The reads are verification steps, refused in setup (FIX-03), and `desktop.type`'s and `desktop.set_clipboard`'s `text` is data FIX-05 checks.
- The driver acts only on the session the wrapper reaches. It doesn't speak Wayland, and works with one display, the `DISPLAY` the image sets.

- `desktop.keys` (`keys`, `window`, `audio` with `file` and `start_ms`; act; fact `keys`, `window`, `duration_ms`, `audio_ms`, `audio_started_ms`, `audio_finished`), `desktop.type` (`text`, `window`, `delay_ms`; act; fact `chars`, `window`, `duration_ms`), `desktop.audio` (`file`; act; fact `file`, `sound_ms`, `duration_ms`), `desktop.clipboard` (`selection`; observe; fact `selection`, `text`, `empty`, `owned`, `text_truncated`), `desktop.set_clipboard` (`text`, `selection`; act, destructive; fact `selection`, `chars`), `desktop.window` (`window`; observe; fact `window`, `found`, `count`, `title`, `class`, `instance`, `x`, `y`, `width`, `height`, `focused`) and `desktop.text` (`window`; observe; fact `window`, `found`, `title`, `nodes`, `text`, `text_truncated`, `focused`, `overflow`, `overflow_reason`). Policy `windows: { <alias>: { title, title_prefix, class } }`, at most 32, optional; binding `wrapper`, `audio_sink`, and `repository`, which Proctor sets. See [Desktop checks](desktop.md).
