#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo long
cat >proctor/proctor.yaml <<'Y'
project: long
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh, instances: { max: 4 } }
drivers:
  cli:
    official: cli
    policy:
      commands:
        much: { program: python3, args: [-I, -c, 'print("x" * 990000)'], kind: observe }
Y
printf 'specifications:\n' >proctor/manifest.yaml
for file in a b c d; do
	echo "  - { id: $(echo $file | tr a-d A-D), path: specs/$file.yaml }" >>proctor/manifest.yaml
	python3 -I - "$file" >"proctor/specs/$file.yaml" <<'P'
import sys

print("scenarios:")
for n in range(12):
    print(f'  - {{ id: {sys.argv[1].upper()}-{n}, name: much text, steps: [{{ id: see, do: cli.run, with: {{ command: much }}, expect: {{ equal: {{ $.exit_code: 0, $.stdout_text: short }} }} }}] }}')
P
done
commit four
HOME=$tmp proctor run --brief --instances 4 >"$tmp/out" 2>"$tmp/err"
echo "exit $?"
python3 -I - "$tmp"/.proctor/logs/*.jsonl <<'P'
import json
import sys

lines = [json.loads(line) for line in open(sys.argv[1])]
for line in lines:
    if "full, so" in line["msg"]:
        print(line["msg"])
print("the last line:", lines[-1]["level"], lines[-1]["msg"])
P
