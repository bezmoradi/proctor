#!/bin/sh
tmp=$(mktemp -d) || exit 9
exports=$PWD/proctor/environments/selfcheck/review/export.py
sim=$(dirname "$(command -v proctor)")/proctor-sim
. proctor/environments/selfcheck/reported-runs/turns.sh

changes='app_logs: { flush_wait: 10ms }'
also="python3 -I \"$exports\" \"\$PROCTOR_LOG\" /v1/logs json \"\$part\$rest\" '{\"record\":{\"severityNumber\":9,\"severityText\":\"INFO\"}}' >\"$tmp/exported\" || exit 9"
stops='kill "$(cat "$PROCTOR_INSTANCE_DIR/pid")"'
turns collected
logged
authoritative_binding
cat >proctor/env/up.sh <<S
#!/bin/sh
d=\$PROCTOR_INSTANCE_DIR
"$sim" otel --addr 127.0.0.1:0 >"\$d/sim.log" 2>&1 &
echo \$! >"\$d/pid"
n=0
until e=\$(grep -oE 'http://127\.0\.0\.1:[0-9]+' "\$d/sim.log" | head -n 1) && [ -n "\$e" ]; do
	n=\$((n + 1))
	[ "\$n" -lt 100 ] || { cat "\$d/sim.log" >&2; exit 1; }
	sleep 0.1
done
printf 'TURNS_LOG=%s\n' "\$e" >"\$PROCTOR_ENV_FILE"
printf 'environment: review\nprograms: { app: { path: "$tmp/app", built_sha256: $sum } }\napp_logs: { otel: "%s" }\ndrivers: { cli: { wrapper: ["$tmp/wrap.sh"], PROCTOR_LOG_env: TURNS_LOG } }\n' "\$e" >"\$d/binding.yaml"
S
commit base
lines=5
collected() {
	run=$1 count=$2
	shift 2
	took "$count"
	say "$run" '^(PASS|FAIL|ERROR) +[A-Z]+|^RESULT: [A-Z]+' proctor run --instances "$count" --report "$tmp/report.json" "$@"
	python3 -I - "$tmp/report.json" <<'P'
import json, sys
found = json.load(open(sys.argv[1])).get("app_log_secrets", {"result": "not read"})
print("the log:", found["result"], found.get("lines", ""), *found.get("secrets", []))
P
	shown report.json said
}
collected one 1
collected two 2
: >"$tmp/downs-last"
collected rehearsal 2 --authoritative --rehearse --base HEAD
