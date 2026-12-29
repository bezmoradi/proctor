#!/bin/sh
. proctor/environments/selfcheck/hiding/lib.sh

config short 'code: { program: printf, args: ["4k7\n"], kind: observe }
        apart: { program: printf, args: ["a4k7b"], kind: observe }
        pin: { program: printenv, args: [PIN], kind: observe, env: [PIN] }' </dev/null
cat >proctor/env/up.sh <<'S'
#!/bin/sh
printf 'environment: review\ndrivers: { cli: { PIN_env: HIDING_PIN } }\n' >"$PROCTOR_INSTANCE_DIR/binding.yaml"
S
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: SHORT-1
    name: a saved value of three characters and a line break
    steps:
      - id: learn
        do: cli.run
        with: { command: code }
        expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: "(?s).{4}" } }
        save: { code: { from: $.stdout_text, secret: true } }
      - { id: again, do: cli.run, with: { command: code }, expect: { equal: { $.exit_code: 0, $.stdout_text: other } } }
  - id: SHORT-2
    name: a bound value of three characters and a line break
    steps:
      - { id: pin, do: cli.run, with: { command: pin }, expect: { equal: { $.exit_code: 0, $.stdout_text: other } } }
  - id: SHORT-3
    name: the three characters inside another word
    steps:
      - { id: apart, do: cli.run, with: { command: apart }, expect: { equal: { $.exit_code: 0, $.stdout_text: other } } }
Y
commit base
HIDING_PIN='7x9
' proctor run --no-progress --report "$tmp/report.json" >"$tmp/said" 2>&1
code=$?
echo "exit $code"
if [ "$code" != 1 ]; then
	cat "$tmp/said"
	exit 9
fi
python3 -I - "$tmp/report.json" "$tmp/said" <<'P'
import json
import sys

report, said = (open(path).read() for path in sys.argv[1:])
for scenario in json.loads(report)["scenarios"]:
    for step in scenario["steps"]:
        for claim in step.get("assertions", []):
            if claim["result"] == "FAIL":
                print(scenario["id"], step["id"], json.dumps(claim["actual"]))
                if claim["kind"] == "save":
                    print(f"{scenario['id']} {step['id']}: {claim['message']}")
for name, text in (("the report", report), ("the terminal", said)):
    print(name, "shows 7x9:", "7x9" in text, "and 4k7 on its own:", "4k7" in text.replace("a4k7b", ""))
P
