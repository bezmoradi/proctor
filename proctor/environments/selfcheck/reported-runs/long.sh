#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo long
cat >proctor/proctor.yaml <<'Y'
project: long
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy:
      commands:
        much: { program: python3, args: [-I, -c, 'print("x" * 990000)'], kind: observe }
        slow: { program: sh, args: [-c, 'sleep 13; echo woke'], kind: observe }
Y
python3 - >proctor/specs/a.yaml <<'P'
print("scenarios:")
for n in range(10):
    print(f'  - {{ id: BIG-{n}, name: much text, steps: [{{ id: see, do: cli.run, with: {{ command: much }}, expect: {{ equal: {{ $.exit_code: 0, $.stdout_text: short }} }} }}] }}')
print('  - { id: SLOW, name: takes long, steps: [{ id: wait, do: cli.run, with: { command: slow }, timeout: 30s, expect: { equal: { $.exit_code: 0, $.stdout_text: "woke\n" } } }] }')
P
commit base
HOME=$tmp proctor run --brief >"$tmp/out" 2>"$tmp/err"
echo "exit $?"
python3 - "$tmp"/.proctor/logs/*.jsonl <<'P'
import json
import sys

lines = [json.loads(line) for line in open(sys.argv[1])]
full = [i for i, line in enumerate(lines) if "full, so" in line["msg"]]
for i in full:
    print(lines[i]["msg"])
shown = [line for line in lines[full[-1]:] if line["msg"] == "progress"]
slow = [line for line in shown if [run["scenario"] for run in line["running"]] == ["SLOW"]]
print("lines about the slow scenario after that:", "some" if slow else "none")
if slow:
    last = slow[-1]
    print(last["level"], last["done"], "of", last["of"], "done,", last["failed"], "failed,", last["errors"], "errors, instance", last["running"][0]["instance"], "for 0 to 20 s:", 0 <= last["running"][0]["for_s"] <= 20)
print("the last line:", lines[-1]["level"], lines[-1]["msg"])
P
