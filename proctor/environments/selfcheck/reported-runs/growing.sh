#!/bin/sh
. proctor/environments/selfcheck/reported-runs/lib.sh
export GOMAXPROCS=512

suite() {
	repo "$1"
	cat >proctor/proctor.yaml <<Y
project: $1
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh, instances: { max: $2 } }
drivers: { cli: { official: cli, policy: { commands: { see: { program: sh, args: [-c, 'sleep $3; echo seen'], kind: observe }, first: { program: echo, args: [first], kind: observe } } } } }
Y
	printf 'specifications:\n  - { id: first, path: specs/first.yaml, place: every_instance_first }\n  - { id: all, path: specs/all.yaml, split: scenarios }\n' >proctor/manifest.yaml
	printf '%s\n' 'scenarios: [{ id: FIRST, name: the environment is there, steps: [{ id: see, do: cli.run, with: { command: first }, expect: { equal: { $.exit_code: 0, $.stdout_text: "first\n" } } }] }]' >proctor/specs/first.yaml
	echo scenarios: >proctor/specs/all.yaml
	for n in $(seq "$4"); do
		printf '%s\n' "  - { id: S-$n, name: see $n, steps: [{ id: see, do: cli.run, with: { command: see }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: \"seen\\n\" } } }] }" >>proctor/specs/all.yaml
	done
	cat >proctor/env/up.sh <<'U'
#!/bin/sh
echo 'environment: here' >"$PROCTOR_INSTANCE_DIR/binding.yaml"
[ "$PROCTOR_INSTANCE" != "$FAILS" ] || { echo the port is taken; exit 4; }
[ "$PROCTOR_INSTANCE" != "$EDITS" ] || echo edited >>app.txt
U
	commit base
}

told() {
	echo "$1: exit $(cat "$tmp/$1.exit")"
	grep -E '^proctor run: (instance|[0-9]+ instance)|^(Instance|ERROR|NOTE|RESULT)' "$tmp/$1.txt" |
		sed -E 's/^(proctor run: 1 instance), .*/\1/; s/: [0-9]+ of ([0-9]+) scenarios done, after [0-9]+s$/: N of \1 scenarios done/; s/(added after) [0-9]+s/\1 N s/; s/(ok) [0-9.]+m?s/\1 N s/g; s#see [^ ]*up.log#see up.log#'
}

counted() {
	python3 -I -c 'import json, sys
d = json.load(open(sys.argv[1]))
runs = d["instances"]["runs"]
print("instances", [r["index"] for r in runs], "added", [r["index"] for r in runs if "added_after_ms" in r], "scenarios", d["summary"]["scenarios"], "passed", d["summary"]["passed"])
print("each instance ran", all(any(s["instance"] == r["index"] and s["id"] != "FIRST" for s in d["scenarios"]) for r in runs), "and FIRST ran", sum(s["id"] == "FIRST" for s in d["scenarios"]), "times")' "$tmp/$1.json"
}

begun() {
	proctor run --no-progress --report "$tmp/$1.json" >"$tmp/$1.txt" 2>&1
	echo $? >"$tmp/$1.exit"
}
chosen() { until grep -q "^proctor run: 1 instance" "$tmp/$1.txt"; do sleep 0.1; done; }
kept() { proctor env "$1" --instance "$2" >"$tmp/env-$1-$2-${PWD##*/}.txt" 2>&1 || echo "env $1 --instance $2: $(cat "$tmp/env-$1-$2-${PWD##*/}.txt")"; }
