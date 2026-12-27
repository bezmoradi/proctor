#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/turns.sh

changes='app_logs: { flush_wait: 10ms, approved: { fields: [item] } }
transcripts:
  scrub:
    - { name: duration, path: $.duration_ms, numbered: false }
    - { name: cpu_user, path: $.cpu_user_ms, numbered: false }
    - { name: cpu_system, path: $.cpu_system_ms, numbered: false }
    - { name: max_rss, path: $.max_rss_kib, numbered: false }'
keeps='transcript: true
    approved_log: true'
also='printf "{\"level\":\"INFO\",\"msg\":\"shown\",\"item\":\"%s\"}\n" "$part$rest" >>"$PROCTOR_LOG"'
turns kept abc -xyz
sed 's/extra_args: 1/env: [PROCTOR_LOG], &/' proctor/proctor.yaml >"$tmp/config" && cp "$tmp/config" proctor/proctor.yaml
cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
: >"$d/app.log"
printf 'TURNS_LOG=%s/app.log\n' "$d" >"$PROCTOR_ENV_FILE"
printf 'environment: review\napp_logs: { file: "%s/app.log" }\ndrivers: { cli: { PROCTOR_LOG_env: TURNS_LOG } }\n' "$d" >"$d/binding.yaml"
S
commit base
result='^(PASS|FAIL|ERROR) +[A-Z]+|(transcript|log)_[a-z_]+|^RESULT: [A-Z]+'
lines=5
kept() {
	took "$2"
	rm -rf "$tmp/received"
	say "$1" "$result" proctor run --instances "$2" --received "$tmp/received"
	shown received said
}
kept first 1
mkdir -p proctor/approved/shows
cp "$tmp/received/shows/"SHOWS.* proctor/approved/shows/ || cat "$tmp/said"
kept one 1
kept two 2
