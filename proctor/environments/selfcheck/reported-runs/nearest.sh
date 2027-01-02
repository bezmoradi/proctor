#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo nearest
cat >proctor/proctor.yaml <<'Y'
project: nearest
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy:
      commands:
        prints: { program: python3, args: [-I, -c, 'for n in range(1, 61): print(f"row {n}: " + ("the order was Cancelled by the shop" if n == 40 else "nothing happened here"))'], kind: observe }
        fails: { program: sh, args: [-c, 'echo reading; echo "no such table: orders" >&2; exit 3'], kind: observe }
        hangs: { program: sh, args: [-c, 'echo waiting for the lock; sleep 30'], kind: observe, timeout: 1s }
        floods: { program: python3, args: [-I, -c, 'print("progress " * 200000); print("FATAL: the real reason"); raise SystemExit(3)'], kind: observe }
        wide: { program: python3, args: [-I, -c, 'print("~" * 900000 + "the end of a sentence that is here")'], kind: observe }
        token: { program: echo, args: [hidden-word-4711], kind: observe }
        leaks: { program: sh, args: [-c, 'i=0; while [ $i -lt 9 ]; do i=$((i + 1)); echo "line $i of the output"; done; echo "token=hidden-word-4711"; exit 4'], kind: observe }
        serves: { program: sh, args: [-c, 'echo starting; echo listening; sleep 30'], kind: act, start: true, targets: [server], grace: 100ms }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: NEAR, name: a word in another letter case, steps: [{ id: see, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: "was cancelled by" } } }] }
  - { id: NOWHERE, name: a word that is nowhere, steps: [{ id: see, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: "ZZQQ" } } }] }
  - { id: CODE, name: a program that fails, steps: [{ id: see, do: cli.run, with: { command: fails }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: reading } } }] }
  - { id: KILLED, name: a program that hangs, steps: [{ id: see, do: cli.run, with: { command: hangs }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: waiting } } }] }
  - id: WAITS
    name: waits for the end of a program that goes on
    steps:
      - { id: start, do: cli.start, as: server, with: { command: serves }, expect: { equal: { $.started: true } } }
      - { id: up, do: cli.output, on: server, eventually: { within: 5s, every: 100ms }, expect: { contains: { $.stdout_text: listening } } }
      - { id: ended, do: cli.output, on: server, eventually: { within: 500ms, every: 100ms }, expect: { equal: { $.exited: true, $.exit_code: 0 } } }
  - { id: FLOODS, name: an output that is cut, steps: [{ id: see, do: cli.run, with: { command: floods }, expect: { equal: { $.exit_code: 0, $.stdout_truncated: true } } }] }
  - { id: WIDE, name: a large answer, steps: [{ id: see, do: cli.run, with: { command: wide }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: "WHAT COMES FIRST IS NOWHERE, UNLIKE WHAT COMES NEXT: the end of a sentence that is here" } } }] }
  - id: SECRETEND
    name: a secret ends the output
    steps:
      - { id: learn, do: cli.run, with: { command: token }, save: { word: { from: $.stdout_text, capture: "(\\S+)", secret: true } }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: word } } }
      - { id: see, do: cli.run, with: { command: leaks }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: line } } }
  - id: SECRETNEAR
    name: the nearest text reaches into a secret
    steps:
      - { id: learn, do: cli.run, with: { command: token }, save: { word: { from: $.stdout_text, capture: "(\\S+)", secret: true } }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: word } } }
      - { id: see, do: cli.run, with: { command: leaks }, expect: { equal: { $.exit_code: 4 }, contains: { $.stdout_text: "token=hidden-w0rd" } } }
  - id: SECRETASKED
    name: the expected text holds a secret
    steps:
      - { id: learn, do: cli.run, with: { command: token }, save: { word: { from: $.stdout_text, capture: "(\\S+)", secret: true } }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: word } } }
      - { id: see, do: cli.run, with: { command: leaks }, expect: { equal: { $.exit_code: 4 }, contains: { $.stdout_text: "token:${word}" } } }
  - id: SECRETFOUND
    name: a pattern reaches into a secret
    steps:
      - { id: learn, do: cli.run, with: { command: token }, save: { word: { from: $.stdout_text, capture: "(\\S+)", secret: true } }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: word } } }
      - { id: see, do: cli.run, with: { command: leaks }, expect: { equal: { $.exit_code: 4 }, contains: { $.stdout_text: line }, excludes: { $.stdout_text: { pattern: "token=[a-z]+" } } } }
  - id: CLOSED
    name: writes to an input that is closed
    steps:
      - { id: start, do: cli.start, as: server, with: { command: serves, close_stdin: true }, expect: { equal: { $.started: true } } }
      - { id: write, do: cli.stdin, on: server, with: { text: late }, expect: { equal: { $.closed: false } } }
      - { id: read, do: cli.output, on: server, eventually: { within: 5s, every: 100ms }, expect: { contains: { $.stdout_text: listening } } }
Y
commit base
HOME=$tmp proctor run --brief --no-progress >"$tmp/out" 2>"$tmp/err"
echo "exit $?"
sed -E 's/after [01]\.[0-9] s/after N s/' "$tmp/out"
python3 -I - "$tmp"/.proctor/logs/*.jsonl <<'P'
import json
import sys

for line in map(json.loads, open(sys.argv[1])):
    if line["msg"] == "step answer" and "claims" not in line:
        print("in the log:", line["level"], line["step"], json.dumps(line["answer"]["stdout_text"]))
P
echo "the secret is shown $(grep -c 'hidden-w\(ord\|o\)' "$tmp/out") times"
