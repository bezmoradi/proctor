#!/bin/sh
. proctor/environments/selfcheck/hiding/lib.sh

config numbers 'fact: { program: cat, args: [proctor/env/fact.json], kind: observe }
        log: { program: sh, args: [proctor/env/log.sh], kind: observe, env: [PROCTOR_LOG] }
        fail: { program: sh, args: [proctor/env/fail.sh], kind: observe, env: [PROCTOR_LOG] }' <<'Y'
app_logs: { flush_wait: 10ms, approved: { fields: [item] } }
Y
with_log
cat >proctor/env/log.sh <<'S'
printf '{"level":"INFO","msg":"5551234 and 95551234","item":"gate-key-75551234"}\n' >>"$PROCTOR_LOG"
echo logged
S
cat >proctor/env/fail.sh <<'S'
printf '{"level":"ERROR","msg":"no gate-key-75551234 or 955512340"}\n' >>"$PROCTOR_LOG"
echo logged
S
cat >proctor/env/fact.json <<'J'
{
  "password": 5551234,
  "code": "door-key-9",
  "api_key": "gate-key-7",
  "alone": "5551234",
  "sentence": "call 5551234.",
  "listed": "(5551234,5551234)",
  "signed": "x=-5551234;",
  "longer": "95551234 and 55512340",
  "decimal": "5551234.5 and 1.5551234",
  "word": "v5551234 and 5551234ms",
  "both": "5551234 beside 95551234",
  "after-text": "door-key-95551234",
  "before-text": "5551234door-key-9",
  "between-texts": "door-key-95551234door-key-9",
  "longer-after-text": "door-key-955512340 and 5551234",
  "decimal-after-text": "door-key-95551234.5"
}
J
cat >proctor/env/down.sh <<'S'
#!/bin/sh
echo "no answer to gate-key-75551234 or 955512340" >&2
exit 1
S
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: HIDE-1
    name: each text that holds the number
    steps:
      - id: learn
        do: cli.run
        with: { command: fact }
        expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_json.code: "door.*" }, present: [$.stdout_json.password] }
        save: { code: { from: $.stdout_json.code, capture: "(.+)", secret: true } }
      - id: show
        do: cli.run
        with: { command: fact }
        expect:
          equal:
            $.exit_code: 0
            $.stdout_json.alone: ""
            $.stdout_json.sentence: ""
            $.stdout_json.listed: ""
            $.stdout_json.signed: ""
            $.stdout_json.longer: ""
            $.stdout_json.decimal: ""
            $.stdout_json.word: ""
            $.stdout_json.both: ""
            $.stdout_json['after-text']: ""
            $.stdout_json['before-text']: ""
            $.stdout_json['between-texts']: ""
            $.stdout_json['longer-after-text']: ""
            $.stdout_json['decimal-after-text']: ""
  - id: HIDE-2
    name: a log line that holds the number
    approved_log: true
    steps:
      - id: learn
        do: cli.run
        with: { command: fact }
        expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.password] }
      - { id: log, do: cli.run, with: { command: log }, expect: { equal: { $.exit_code: 0, $.stdout_text: "logged\n" } } }
  - id: HIDE-3
    name: an ERROR line that holds the number
    steps:
      - id: learn
        do: cli.run
        with: { command: fact }
        expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.password] }
      - { id: fail, do: cli.run, with: { command: fail }, expect: { equal: { $.exit_code: 0, $.stdout_text: "logged\n" } } }
Y
commit base
proctor run --no-progress --json --received "$tmp/received" >"$tmp/report.json" 2>"$tmp/said"
code=$?
echo "exit $code"
if [ "$code" != 1 ]; then
	cat "$tmp/said" "$tmp/report.json"
	exit 9
fi
python3 - "$tmp/report.json" <<'P'
import json
import sys

report = json.load(open(sys.argv[1]))
for step in report["scenarios"][0]["steps"]:
    for claim in step.get("assertions", []):
        if claim["result"] == "FAIL":
            print(claim["target"], json.dumps(claim["actual"]))
for line in report["scenarios"][2]["app_logs"]["unexpected"]:
    print(line["line"])
P
cat "$tmp/received/a/HIDE-2.log"
proctor run --no-progress --only HIDE-1 2>&1 | grep "no answer"
