#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo files
cat >proctor/proctor.yaml <<'Y'
project: files
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli: { official: cli, policy: { commands: { see: { program: echo, args: [seen], kind: observe, targets: [see] } } } }
Y
spec() {
	printf '  - { id: %s, path: specs/%s.yaml }\n' "$1" "$1" >>proctor/manifest.yaml
	printf 'scenarios:\n' >"proctor/specs/$1.yaml"
}
scenario() {
	cat >>"proctor/specs/$1.yaml" <<Y
  - id: $2
    name: sees $2
    steps:
      - { id: see, do: cli.run, with: { command: see }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: "seen\\n" } }$3 }
Y
}
echo specifications: >proctor/manifest.yaml
for f in a b c d e f; do
	for i in 1 2 3 4 5 6; do
		spec "$f$i"
		scenario "$f$i" "$f$i" ', eventually: { within: 2s, every: 500ms }'
		scenario "$f$i" "$f$i-all" ', timeout: 1h'
	done
done
scenario a3 b2 ''
scenario a3 a3-two ''
scenario a3 a3-two ''
scenario b2 a5 ''
scenario b2 a2 ', then: 1'
rm proctor/specs/b4.yaml
printf '  - [\n' >>proctor/specs/c1.yaml
scenario f6 b2 ''
printf '  - { id: a1, path: specs/g.yaml }\n  - { id: g, path: specs/a1.yaml }\n' >>proctor/manifest.yaml
printf 'scenarios:\n' >proctor/specs/g.yaml
scenario g g ''
commit base
report() {
	GOMAXPROCS=$1 proctor validate --json | sed -E 's/"start_ms": [0-9]+/"start_ms": 0/'
}
report 1 >"$tmp/one.json"
for run in 1 2 3 4 5 6 7 8; do
	report 8 >"$tmp/several.json"
	cmp -s "$tmp/one.json" "$tmp/several.json" || echo "run $run on 8 cores: another report than on one"
done
python3 -c '
import json, sys
for f in json.load(sys.stdin)["report"]["findings"]:
    said, _, note = f["message"].partition("; until every listed specification")
    if "timeout is 1h" not in said:
        print(f["rule"], f["path"], said.split(";")[0].split(" (")[0], "(whole set)" if note else "-")
' <"$tmp/one.json"
