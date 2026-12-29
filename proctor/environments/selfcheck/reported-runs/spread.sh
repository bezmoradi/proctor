#!/bin/sh
reader=$PWD/proctor/environments/selfcheck/reported-runs/spread.py
. proctor/environments/selfcheck/reported-runs/lib.sh
repo spread
plain=$(printf 'part~one~4711\npart~two~4712\npart~three~4713')
SPREAD_KEY=$plain keeps='' saves='' more=''
export SPREAD_KEY
cat >proctor/proctor.yaml <<'Y'
project: spread
manifest: manifest.yaml
secrets: [key]
drivers:
  cli:
    official: cli
    policy:
      commands:
        app: { program: sh, args: [app.sh], file_args: [], env: [APP_LOG, SPREAD_TMP], kind: observe, targets: [items], extra_args: 1 }
app_logs: { flush_wait: 10ms, unparsed: allow, approved: { fields: [item] } }
environment: { up: env/up.sh, down: env/down.sh, instances: { max: 2 } }
Y
cat >proctor/manifest.yaml <<'Y'
specifications:
  - { id: a, path: specs/a.yaml }
  - { id: b, path: specs/b.yaml }
Y
cat >proctor/env/up.sh <<U
#!/bin/sh
d=\$PROCTOR_INSTANCE_DIR
: >"\$d/app.log"
mkdir "\$d/work"
printf 'APP_LOG_FILE=%s/app.log\nSPREAD_TMP=%s\n' "\$d" "$tmp" >"\$PROCTOR_ENV_FILE"
cat >"\$d/binding.yaml" <<B
environment: review
secrets: { key: { env: SPREAD_KEY } }
app_logs: { file: "\$d/app.log" }
drivers:
  cli: { APP_LOG_env: APP_LOG_FILE, SPREAD_TMP_env: SPREAD_TMP }
B
[ -z "\${SPREAD_FILES:-}" ] || echo "  files: { roots: { work: '\$d/work' } }" >>"\$d/binding.yaml"
U
cat >app.sh <<'A'
said() { printf "$1" >>"$APP_LOG"; }
case $1 in
whole) said 'the key is part~one~4711\npart~two~4712\npart~three~4713 it was\n' ;;
crlf) said 'the key is part~one~4711\r\npart~two~4712\r\npart~three~4713\r\n' ;;
begin) said 'the key is part~one~4711\npart~two~4712\n' ;;
end) said 'part~three~4713\n' ;;
slowly) said 'part~one~4711\npart~tw'; sleep 0.3; said 'o~4712\npart~three~4713\n' ;;
unended) said 'part~one~4711\npart~two~4712\npart~three~4713' ;;
escaped) said '{"level":"INFO","msg":"part~one~4711\\\\npart~two~4712\\\\npart~three~4713"}\n' ;;
crash) said 'panic: part~one~4711\npart~two~4712\npart~three~4713\n' ;;
apart) said 'part~two~4712\nnothing\npart~one~4711\npart~three~4713\n' ;;
quiet) said '{"level":"INFO","msg":"fine"}\n' ;;
file) said '{"level":"INFO","msg":"fine"}\n'; printf 'part~one~4711\npart~two~4712\npart~three~4713\nafter\n' >"$(dirname "$APP_LOG")/work/key" ;;
shows) said 'part~one~4711\npart~two~4712\npart~three~4713\n'; : >"$SPREAD_TMP/shown" ;;
learns)
	n=0
	until [ -e "$SPREAD_TMP/shown" ] || [ $n -gt 300 ]; do n=$((n + 1)); sleep 0.1; done
	sleep 1
	printf 'part~one~4711\npart~two~4712\npart~three~4713\n'
	;;
esac
echo done >&2
A

scenario() {
	id=$1 what=$2
	shift 2
	printf '%s\n' "scenarios: [{ id: $id, name: n, ${keeps}steps: [{ id: s, do: cli.run, with: { command: app, args: [$what] }, timeout: 40s, expect: { equal: { \$.exit_code: 0, \$.stderr_text: \"done\n\" } }$saves }$more] }]"
}

checked() {
	label=$1
	shift
	rm -rf "${TMPDIR:?}"/* proctor/approved
	proctor run --report "$tmp/run.json" "$@" >"$tmp/said" 2>&1
	code=$?
	python3 -I "$reader" "$label" "$code" "$tmp" "$TMPDIR"
}

runs() {
	label=$1
	scenario A-1 "$2" >proctor/specs/a.yaml
	scenario B-1 "$3" >proctor/specs/b.yaml
	checked "$label" --instances 1
}
