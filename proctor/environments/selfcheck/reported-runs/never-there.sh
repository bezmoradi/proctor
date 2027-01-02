#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo never-there
cat >proctor/proctor.yaml <<'Y'
project: never-there
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy:
      commands:
        prints: { program: echo, args: ['{"note": "ready", "trace": "at line 12 of main.go", "tags": ["a", "b-77"]}'], kind: observe }
Y
spec() {
  cat >proctor/specs/a.yaml
  commit "$1"
}
spec base <<'Y'
scenarios:
  - id: CLEAN
    name: no pattern is there
    steps:
      - { id: see, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_text: [Traceback, { pattern: "[0-9a-f]{8}-[0-9a-f]{4}" }], $.stdout_json: { pattern: "^[0-9]+$" } } } }
  - id: TEXT
    name: a pattern is in a text
    steps:
      - { id: see, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_text: [Traceback, { pattern: "line [0-9]+" }] } } }
  - id: INSIDE
    name: a pattern is in an element of an answer
    steps:
      - { id: see, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_json: { pattern: "-[0-9]+$" } } } }
  - id: SAVED
    name: a saved value is in a pattern as text
    steps:
      - { id: first, do: cli.run, with: { command: prints }, save: { note: $.stdout_json.note }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready } } }
      - { id: see, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_json: { pattern: "^${note}$" } } } }
Y
HOME=$tmp proctor run --brief --no-progress
echo "exit $?"
sed -i.bak -e 's/line \[0-9\]+/lines? [0-9]+/' -e 's/Traceback, { pattern: "\[0-9a-f\].*{4}" }/Traceback/' proctor/specs/a.yaml
rm proctor/specs/a.yaml.bak
commit changed
echo "--- diff"
proctor diff --brief --base HEAD~1 >"$tmp/diff"
code=$?
sed -E 's/in [0-9a-f]{12} against [0-9a-f]{12}/in HEAD against BASE/' "$tmp/diff"
echo "exit $code"
echo "--- a whole run that passes"
spec seen <<'Y'
scenarios:
  - id: ALL
    name: texts that no answer holds, and one that another step's answer holds
    steps:
      - { id: see, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_text: [Tracebak, { pattern: "x{3}" }], $.stderr_text: [main.go, "line ${run.id}"] } } }
      - { id: again, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_text: Tracebak } } }
    cleanup:
      - { id: after, do: cli.run, eventually: { within: 1s, every: 100ms }, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_text: Panik } } }
  - id: OTHER
    name: no excluded text of its own
    steps:
      - { id: see, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready } } }
Y
HOME=$tmp proctor run --no-progress --report "$tmp/r.json" | grep -A1 "^Note: no answer"
python3 -I -c 'import json, sys; print(json.dumps(json.load(open(sys.argv[1]))["excludes_never_seen"]))' "$tmp/r.json"
echo "one scenario: $(HOME=$tmp proctor run --no-progress --only ALL | grep -c "^Note: no answer")"
echo "--- refused"
spec wrong <<'Y'
scenarios:
  - id: WRONG
    name: patterns that can't be used
    steps:
      - { id: empty, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_text: { pattern: "x*" } } } }
      - { id: open, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_text: { pattern: "(x" } } } }
      - { id: key, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_text: { regexp: x } } } }
      - { id: twice, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_text: [{ pattern: x }, x, { pattern: x }] } } }
      - { id: pinned, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_json.note: { pattern: "r.ady" } } } }
      - { id: secret, do: cli.run, with: { command: prints }, expect: { equal: { $.exit_code: 0, $.stdout_json.note: ready }, excludes: { $.stdout_text: { pattern: "${secret.key}" } } } }
Y
proctor validate >"$tmp/refused"
code=$?
grep "^INVALID.*\(EXE\|AUTH\)" "$tmp/refused"
echo "exit $code"
