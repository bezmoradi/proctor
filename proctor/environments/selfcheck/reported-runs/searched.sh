#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/turns.sh

changes='app_logs: { flush_wait: 10ms }'
also_logs
lines=5
searched() {
	took "$2"
	say "$1" '^(PASS|FAIL|ERROR) +[A-Z]+|^RESULT: [A-Z]+' proctor run --instances "$2" --report "$tmp/report.json"
	python3 - "$tmp/report.json" <<'P'
import json, sys
found = json.load(open(sys.argv[1]))["app_log_secrets"]
print("the log:", found["result"], found["lines"], *found.get("secrets", []), *(["(truncated by down)"] if "was truncated once" in found.get("note", "") else []))
P
	shown report.json said
}
stops='rm "$PROCTOR_INSTANCE_DIR/app.log"'
turns removed
logged
commit base
searched one 1
searched two 2
stops=': >"$PROCTOR_INSTANCE_DIR/app.log"'
turns emptied
logged
commit base
searched emptied 2
