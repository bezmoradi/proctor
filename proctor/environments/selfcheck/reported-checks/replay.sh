#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo replay
cat >proctor/proctor.yaml <<Y
project: reported-replay
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  app: { official: cli, policy: { commands: { mark: { program: sh, args: [-c, 'echo "\$1" >>"$tmp/ran"; echo "\$1"', mark], kind: observe, extra_args: 1 } } } }
Y
echo 'specifications:' >proctor/manifest.yaml
for id in a b c d; do
	group=
	case $id in
	b | c) group=', group: pair' ;;
	esac
	echo "  - { id: $id, path: specs/$id.yaml$group }" >>proctor/manifest.yaml
	echo 'scenarios:' >proctor/specs/$id.yaml
	for n in 1 2; do
		cat >>proctor/specs/$id.yaml <<Y
  - id: $id$n
    name: marks $id$n
    steps:
      - { id: mark, do: app.run, with: { command: mark, args: [$id$n] }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: "$id$n\n" } } }
Y
	done
done

order() {
	rm -f "$tmp/ran"
	proctor run --no-progress --only "$1" --report "$tmp/r.json" >"$tmp/said" || cat "$tmp/said"
	python3 -c 'import json, sys; print(sys.argv[2] + ": " + " ".join(open(sys.argv[3]).read().split()) + "; the report says " + ",".join(json.load(open(sys.argv[1]))["instances"]["runs"][0]["specifications"]))' "$tmp/r.json" "$1" "$tmp/ran"
}
order d,a
order a,d
order d2,a1,d1
order c,a
python3 -c 'import json, sys; p = json.load(open(sys.argv[1]))["provenance"]["platform"]; print("platform:", p["os"] in ("linux", "darwin"), p["arch"] in ("amd64", "arm64"), p["cpus"] > 0)' "$tmp/r.json"
grep -cE '^Platform:        (linux|darwin)/(amd64|arm64), [0-9]+ CPUs?$' "$tmp/said"
