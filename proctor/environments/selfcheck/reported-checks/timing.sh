#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo timing
cat >proctor/proctor.yaml <<Y
project: reported-timing
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  app:
    official: cli
    policy:
      commands:
        read: { program: sh, args: [-c, 'sleep "\$1"; echo ready', read], kind: observe, extra_args: 1 }
        token: { program: echo, args: ['{"token":"hunter2hunter2"}'], kind: observe }
        leak: { program: echo, args: ['session hunter2hunter2'], kind: observe }
        hold: { program: sh, args: [-c, 'until [ -e "$tmp/go" ]; do sleep 0.1; done; echo go'], kind: observe }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: WRONG
    name: fails at once
    steps:
      - { id: read, do: app.run, with: { command: read, args: ["0"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "done\n" } } }
  - id: BROKEN
    name: can't be read
    steps:
      - { id: read, do: app.run, with: { command: read, args: ["9"] }, timeout: 500ms, expect: { equal: { $.exit_code: 0, $.stdout_text: "ready\n" } } }
  - id: LEAK
    name: fails on a value that only a later scenario shows to be secret
    steps:
      - { id: read, do: app.run, with: { command: leak }, expect: { equal: { $.exit_code: 0, $.stdout_text: "no session\n" } } }
  - id: TOKEN
    name: reads the secret
    steps:
      - { id: read, do: app.run, with: { command: token }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.token] } }
  - id: LATE
    name: the first answer comes after the window
    steps:
      - { id: read, do: app.run, with: { command: read, args: ["1.5"] }, eventually: { within: 1s, every: 500ms }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ready\n" } } }
  - id: THIN
    name: reads slower than every
    steps:
      - { id: read, do: app.run, with: { command: read, args: ["0.7"] }, consistently: { for: 2s, every: 100ms }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ready\n" } } }
  - id: STEADY
    name: every read in time
    steps:
      - { id: read, do: app.run, with: { command: read, args: ["0"] }, eventually: { within: 5s, every: 500ms }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ready\n" } } }
  - id: HOLD
    name: waits for this check
    steps:
      - { id: hold, do: app.run, with: { command: hold }, timeout: 60s, expect: { equal: { $.exit_code: 0, $.stdout_text: "go\n" } } }
Y

proctor run --report "$tmp/report.json" >"$tmp/said" 2>"$tmp/progress" &
run=$!
tries=0
until grep -q ' STEADY' "$tmp/progress" || ! kill -0 "$run" 2>/dev/null; do
	tries=$((tries + 1))
	[ "$tries" -le 200 ] || { echo "the run never got there"; cat "$tmp/progress" "$tmp/said"; exit 9; }
	sleep 0.1
done
echo "while the run goes:"
grep -A1 -E '(FAIL|ERROR) ' "$tmp/progress" | grep 'cause:' | sed 's/^ *//'
touch "$tmp/go"
wait "$run"
echo "exit $?"
echo "the secret, while the run goes: $(grep -c hunter2 "$tmp/progress"), at the end: $(grep -c hunter2 "$tmp/said")"
grep -o 'got "session .*' "$tmp/said" | sort -u
grep -E 'after its window|fewer samples' "$tmp/said" | sed -E 's/after 1\.[5-9][0-9]*s of/after 1.5s or more of/; s/\([2-4] of 21/(a few of 21/'
grep -cE '"reason": "(late|thinned)"' "$tmp/report.json"
