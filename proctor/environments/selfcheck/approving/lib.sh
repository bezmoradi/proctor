#!/bin/sh
tmp=$(mktemp -d) || exit 9
helper=$PWD/proctor/environments/selfcheck/approving/answer.py
. proctor/environments/selfcheck/review/lib.sh

repo approving
cat >proctor/proctor.yaml <<'Y'
project: approving
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        order: { program: sh, args: [order.sh], file_args: [], kind: observe, extra_args: 1, env: [PROCTOR_LOG] }
app_logs: { flush_wait: 10ms, approved: { fields: [item] } }
transcripts:
  scrub:
    - { name: duration, path: $.duration_ms, numbered: false }
    - { name: cpu_user, path: $.cpu_user_ms, numbered: false }
    - { name: cpu_system, path: $.cpu_system_ms, numbered: false }
    - { name: max_rss, path: $.max_rss_kib, numbered: false }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
: >"$d/app.log"
printf 'ORDER_LOG=%s/app.log\n' "$d" >"$PROCTOR_ENV_FILE"
printf 'environment: review\napp_logs: { file: "%s/app.log" }\ndrivers: { cli: { PROCTOR_LOG_env: ORDER_LOG } }\n' "$d" >"$d/binding.yaml"
S
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: ONE
    name: one order
    transcript: true
    approved_log: true
    steps:
      - { id: order, do: cli.run, with: { command: order, args: [tea] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: "ordered" } } }
tables:
  - id: MANY
    name: several orders
    approved_log: true
    columns: [id, item]
    rows:
      - [MANY-1, milk]
      - [MANY-2, salt]
    steps:
      - { id: order, do: cli.run, with: { command: order, args: ["${row.item}"] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: "ordered" } } }
Y

app() {
	cat >order.sh <<S
echo "$1"
printf '{"level":"INFO","msg":"$2","item":"%s"}\n' "\$1" >>"\$PROCTOR_LOG"
S
}

plain() {
	sed -E -e "s#$tmp#TMP#g" -e 's/[0-9a-f]{64}/SHA/g' -e 's/run [0-9a-f]{12}/run ID/g'
}

runs() {
	echo "== $1"
	rm -rf "$tmp/received"
	proctor run --no-progress --received "$tmp/received" >"$tmp/said" 2>&1
	code=$?
	if [ ! -d "$tmp/received" ] && [ "$code" != 0 ]; then
		cat "$tmp/said"
		exit 9
	fi
	echo "run exit $code"
	grep -oE 'proctor/approved/[^:]*: (no approved|differs)[^:(;,]*' "$tmp/said"
}

approves() {
	python3 "$helper" "$1" proctor approve --received "$tmp/received" "${2:---all}" | plain | grep -v '^Received:\|^Proctor can'
}

held() {
	find proctor/approved -type f | LC_ALL=C sort | while read -r f; do
		echo "$f: $(grep -E 'ordered|INFO' "$f" | tr -s ' ' | tr '\n' '|')"
	done
}
