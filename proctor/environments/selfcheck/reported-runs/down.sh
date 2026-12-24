#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

repo down
config
passing
authoritative_binding
printf '#!/bin/sh\necho no >&2\nexit 7\n' >proctor/env/down.sh
commit base
lines=4
result='^RESULT: .*|every scenario passed, but [^(]*failed|EVERY SCENARIO PASSED: .*'
reason() {
	python3 -c 'import json, sys; r = json.load(open(sys.argv[1])); print("reason:", r.get("reason"))' "$tmp/r.json"
}
say local "$result" proctor run --no-progress --report "$tmp/r.json"
reason
say brief "$result" proctor run --brief
say selected "$result" proctor run --no-progress --only A-1
say verdict "$result" proctor report verdict --mode local "$tmp/r.json"
echo change >README
commit head
say authoritative "$result" proctor run --authoritative --rehearse --base HEAD~1 --report "$tmp/r.json"
reason
sed 's/"ok\\n"/"no\\n"/' proctor/specs/a.yaml >"$tmp/x" && cp "$tmp/x" proctor/specs/a.yaml
say failed "$result" proctor run --no-progress --report "$tmp/r.json"
reason
