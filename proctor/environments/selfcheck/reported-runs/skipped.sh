#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

steps() {
	cat <<'Y'
      - { id: fails, do: cli.run, with: { command: look, args: [first] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "other\n" } } }
      - { id: act, do: cli.run, with: { command: change }, expect: { equal: { $.exit_code: 0, $.stdout_text: "changed\n" } } }
      - { id: waits, do: cli.run, with: { command: look, args: [old] }, eventually: { within: 9s, every: 100ms }, expect: { equal: { $.exit_code: 0, $.stdout_text: "new-${run.id}\n" } } }
      - { id: stays, do: cli.run, with: { command: look, args: [old] }, consistently: { for: 8s, every: 100ms }, expect: { equal: { $.exit_code: 0, $.stdout_text: "old\n" } } }
      - { id: absent, do: cli.run, with: { command: look, args: [old] }, never: { for: 7s, every: 100ms }, expect: { equal: { $.exit_code: 0, $.stdout_text: "new\n" } } }
Y
}
repo skipped
changes="        change: { program: sh, args: [-c, 'echo changed'], kind: act, targets: [items] }" config
{
	printf 'scenarios:\n  - id: S-1\n    name: one\n    steps:\n'
	steps
	printf 'tables:\n  - id: T-1\n    name: a table\n    columns: [case, shown]\n    rows:\n      - [one, old]\n    steps:\n'
	steps | sed 's/args: \[old\]/args: ["${row.shown}"]/'
} >proctor/specs/a.yaml
began=$(date +%s)
proctor run --no-progress --log off --json >"$tmp/r.json" 2>"$tmp/said"
echo "exit $?"
if [ $(($(date +%s) - began)) -lt 20 ]; then
	echo 'the skipped act was not waited for'
else
	echo 'the run waited the whole windows'
fi
cat "$tmp/said"
python3 - "$tmp/r.json" <<'P'
import json, sys
for sc in json.load(open(sys.argv[1])).get("scenarios", []):
    for st in sc["steps"]:
        print(sc["id"], st["id"], st["result"], st.get("samples"), st.get("message") or st.get("notice"))
P
