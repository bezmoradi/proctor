#!/bin/sh
. proctor/environments/selfcheck/hiding/lib.sh

config logged-short 'log: { program: sh, args: [log.sh], file_args: [], kind: observe, env: [PIN, PROCTOR_LOG], extra_args: 1 }' </dev/null
cat >log.sh <<'S'
if [ "$1" = bound ]; then value=$(printf %s "$PIN"); else value=$1; fi
printf '{"level":"INFO","msg":"value","value":"%s\\n"}\n' "$value" >>"$PROCTOR_LOG"
printf '%s\n' "$value"
S
printf 'app_logs: { flush_wait: 10ms }\n' >>proctor/proctor.yaml
with_log
sed 's/PROCTOR_LOG_env: HIDING_LOG/&, PIN_env: HIDING_PIN/' proctor/env/up.sh >"$tmp/up" && cat "$tmp/up" >proctor/env/up.sh
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: BOUND
    name: a bound value and its line break in the log
    steps:
      - { id: log, do: cli.run, with: { command: log, args: [bound] }, expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: "[^x]+x[^x]+" } } }
  - id: SAVED
    name: a saved value and its line break in the log
    steps:
      - id: log
        do: cli.run
        with: { command: log, args: ["4817263"] }
        expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: "[0-9]+\n" } }
        save: { code: { from: $.stdout_text, secret: true } }
Y
commit base
for pin in 7x9q2w1 7x9q2w; do
	HIDING_PIN="$pin
" proctor run --no-progress --report "$tmp/report.json" >"$tmp/said" 2>&1
	code=$?
	echo "$((${#pin} + 1)) characters with the line break: exit $code"
	if [ "$code" != 1 ]; then
		cat "$tmp/said"
		exit 9
	fi
	python3 -I - "$tmp/report.json" "$tmp/said" "$pin" <<'P'
import json
import sys

report, said = (open(path).read() for path in sys.argv[1:3])
for scenario in json.loads(report)["scenarios"]:
    print(scenario["id"], *filter(None, (scenario["result"], scenario.get("reason"))))
print("shown:", any(value in text for value in (sys.argv[3], "4817263\\n") for text in (json.dumps(json.loads(report)["scenarios"]), said)))
P
done
