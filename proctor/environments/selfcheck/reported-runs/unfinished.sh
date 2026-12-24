#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

fields() {
	python3 - "$1" <<'P'
import json, sys
try:
    r = json.load(open(sys.argv[1]))
except FileNotFoundError:
    print("no report")
    sys.exit()
print(r["result"], r["exit_code"], r.get("reason"), len(r.get("errors") or []), "error;", " ".join(s["id"] + " " + s["result"] for s in r["scenarios"]))
P
}

killed_in_down() {
	mode=$1
	report=$tmp/$mode.json
	shift
	rm -f "$tmp/downs"
	: >"$tmp/hold"
	proctor run --no-progress --report "$report" "$@" >"$tmp/said" 2>&1 &
	run=$!
	until_there "$tmp/downs"
	kill -9 "$run"
	wait "$run" 2>/dev/null
	rm "$tmp/hold"
	echo "$mode killed in down: $(fields "$report")"
	say "$mode verdict" 'the run was stopped before it ended|the report is unfinished \(reason: unfinished\)|no such file' proctor report verdict --mode "$mode" "$report"
	say "$mode brief" '^RESULT: [A-Z]+' proctor run --no-progress --report "$report" "$@"
	echo "$mode ended: $(fields "$report")"
}

repo unfinished
config
passing
cat >proctor/env/down.sh <<S
#!/bin/sh
: >"$tmp/downs"
while [ -e "$tmp/hold" ]; do sleep 0.1; done
S
authoritative_binding
commit base
lines=3
killed_in_down local
echo change >README
commit head
killed_in_down authoritative --authoritative --rehearse --base HEAD~1
sed -i.was 's/ok.n"/other"/' proctor/specs/a.yaml
rm proctor/specs/a.yaml.was
commit failing
killed_in_down local
killed_in_down authoritative --authoritative --rehearse --base HEAD~1 --approved-head "$(git rev-parse HEAD)"
