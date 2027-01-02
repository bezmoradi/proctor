#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

repo repeated
cat >proctor/proctor.yaml <<Y
project: repeated
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh, instances: { max: 2 } }
drivers:
  cli:
    official: cli
    policy:
      commands:
        third: { program: sh, args: [-c, 'echo \$1 >>$tmp/third; [ \$(wc -l <$tmp/third) -ne 3 ] && echo fine', third], kind: observe, extra_args: 1 }
        steady: { program: echo, args: [fine], kind: observe }
        seed: { program: sh, args: [-c, 'echo \$1 >>$tmp/seeds; echo \$1', seed], kind: act, targets: [seeds], extra_args: 1 }
        seeds: { program: sh, args: [-c, 'grep \$1 $tmp/seeds', seeds], kind: observe, targets: [seeds], extra_args: 2 }
Y
printf 'specifications:\n  - { id: a, path: specs/a.yaml, split: scenarios }\n' >proctor/manifest.yaml
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: THIRD, name: fails the third time, steps: [{ id: see, do: cli.run, with: { command: third, args: ["${run.id}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "fine\n" } } }] }
  - { id: STEADY, name: always passes, steps: [{ id: see, do: cli.run, with: { command: steady }, expect: { equal: { $.exit_code: 0, $.stdout_text: "fine\n" } } }] }
tables:
  - id: T
    name: rows after a setup
    setup: [{ id: seed, do: cli.run, with: { command: seed, args: ["${run.id}"] }, expect: { equal: { $.exit_code: 0 } } }]
    steps: [{ id: see, do: cli.run, with: { command: seeds, args: ["${run.id}", "${row.word}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "${run.id}\n" } } }]
    columns: [case, word]
    rows: [[one, a], [two, b]]
Y
commit base

run() {
	rm -f "$tmp/third" "$tmp/seeds"
	echo "== proctor run $*" | sed "s#$tmp#TMP#g"
	proctor run --no-progress "$@" >"$tmp/out" 2>"$tmp/err"
	echo "exit $?"
	grep -E '^(proctor run: [0-9-]|PROCTOR|FAIL|PASS|ERROR|Repeated|Scenarios:|RESULT|    *[a-z]+ +(PASS|FAIL))' "$tmp/out" "$tmp/err" | sed -E "s#^$tmp/[a-z]+:##; s/; --instances.*//; s#$tmp#TMP#g"
}

run --instances 1 --repeat 4 --report "$tmp/four.json"
python3 -I -c 'import json, sys
d = json.load(open(sys.argv[1]))
print("THIRD in each round:", [(s["round"], s["result"]) for s in d["scenarios"] if s["id"] == "THIRD"])
print("rounds of the table:", [(t["round"], [r["case"] for r in t["rows"]]) for t in d["tables"]])
print("counted once:", d["summary"]["scenarios"], "scenarios,", d["summary"]["failed_ids"], "failed")' "$tmp/four.json"
echo "THIRD had $(sort -u "$tmp/third" | wc -l | tr -d ' ') run ids of $(awk '{ print length }' "$tmp/third" | sort -u | wc -l | tr -d ' ') length in $(wc -l <"$tmp/third" | tr -d ' ') rounds, and the table was set up $(wc -l <"$tmp/seeds" | tr -d ' ') times"
run --instances 2 --repeat 3 --brief --only STEADY,T
run --instances 1 --repeat 3 --brief --only THIRD
run --repeat 1
run --repeat 1001
run --repeat 3 --received "$tmp/received"
run --repeat 3 --authoritative --rehearse --base HEAD

repo mixed
cat >proctor/proctor.yaml <<Y
project: mixed
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers: { cli: { official: cli, policy: { commands: { once: { program: $tmp/once.sh, args: [], kind: observe } } } } }
Y
printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n' >proctor/manifest.yaml
cat >proctor/specs/a.yaml <<'Y'
scenarios: [{ id: MIXED, name: fails and is then gone, steps: [{ id: see, do: cli.run, with: { command: once }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ran\n" } } }] }]
Y
commit base
printf '#!/bin/sh\nrm "$0"\nexit 1\n' >"$tmp/once.sh"
chmod +x "$tmp/once.sh"
run --repeat 2 --brief
