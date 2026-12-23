#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
bin=$(dirname "$(command -v proctor)")
export lines=20
verdicts='^(PASS|FAIL|ERROR) +[A-Z]-[0-9]+|RESULT: [A-Z]+'

repo otlp
mkdir proctor/bin
cp "$here/proctor/environments/selfcheck/review/export.py" proctor/bin/export.py
cat >proctor/proctor.yaml <<'Y'
project: review-otlp
manifest: manifest.yaml
app_logs: { flush_wait: 50ms }
drivers:
  cli:
    official: cli
    policy:
      commands:
        export: { program: sh, args: [-c, 'exec python3 proctor/bin/export.py "$(cat "${instance.dir}/endpoint")" "$@"', export], kind: observe, extra_args: 3 }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/env/up.sh <<S
#!/bin/sh
d=\$PROCTOR_INSTANCE_DIR
"$bin/proctor-sim" otel --addr 127.0.0.1:0 >"\$d/sim.log" 2>&1 &
echo \$! >"\$d/pid"
n=0
until e=\$(sed -n 's#.*\\(http://127\\.0\\.0\\.1:[0-9][0-9]*\\).*#\\1#p' "\$d/sim.log" | head -n 1) && [ -n "\$e" ]; do
	n=\$((n + 1))
	[ "\$n" -lt 100 ] || { cat "\$d/sim.log" >&2; exit 1; }
	sleep 0.1
done
printf '%s' "\$e" >"\$d/endpoint"
printf 'environment: review\napp_logs: { otel: "%s" }\n' "\$e" >"\$d/binding.yaml"
S
printf '#!/bin/sh\nkill "$(cat "$PROCTOR_INSTANCE_DIR/pid")"\n' >proctor/env/down.sh
echo 'scenarios:' >proctor/specs/a.yaml
export_step() {
	printf '  - { id: %s, name: %s, steps: [{ id: s, do: cli.run, with: { command: export, args: [%s, %s, boom] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "%s\\n" } } }] }\n' "$1" "$1" "$2" "$3" "$4" >>proctor/specs/a.yaml
}
export_step T-1 /v1/logs json 200
export_step T-2 /v1/logs grpc 415
export_step T-3 /v1/logs broken 400
export_step T-4 /v1/logs zstd 415
export_step T-5 /v1/traces grpc 415
export_step T-6 /v1/metrics grpc 415
say refused-exports "$verdicts|the receiver refused [^(]*" proctor run --no-progress

repo secrets
cat >proctor/proctor.yaml <<'Y'
project: review-secrets
manifest: manifest.yaml
secrets: [plain, quoted, accented]
app_logs: { flush_wait: 50ms, unparsed: allow }
drivers:
  cli:
    official: cli
    policy:
      commands:
        write: { program: sh, args: [-c, 'printf "%s\n" "$1" >>"${instance.dir}/app.log"; echo "{\"ok\":true}"', write], kind: observe, extra_args: 1 }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
printf '%s\n' "$START" >"$d/app.log"
printf 'A=%s\nB=%s\nC=%s\n' 'zz-4712-abc' 'zz"47\12/x&y' 'zz-é-4712' >"$PROCTOR_ENV_FILE"
printf 'environment: review\napp_logs: { file: "%s/app.log" }\nsecrets: { plain: { env: A }, quoted: { env: B }, accented: { env: C } }\n' "$d" >"$d/binding.yaml"
S
written() {
	echo 'scenarios:' >proctor/specs/a.yaml
	n=0
	while IFS= read -r text; do
		n=$((n + 1))
		quoted=$(printf '%s' "$text" | sed "s/'/''/g")
		printf "  - { id: S-%s, name: s%s, steps: [{ id: s, do: cli.run, with: { command: write, args: ['%s'] }, expect: { equal: { \$.exit_code: 0, \$.stdout_json.ok: true } } }] }\n" "$n" "$n" "$quoted" >>proctor/specs/a.yaml
	done
}
written <<'T'
{"level":"INFO","msg":"zz-4712-abc"}
{"level":"INFO","msg":"zz\"47\\12/x&y"}
{"level":"INFO","msg":"zz\"47\\12\/x\u0026y"}
{"level":"INFO","msg":"zz-\u00e9-4712"}
{"level":"INFO","msg":{"zz\"47\\12/x&y":1}}
{"level":"INFO","msg":"{\"p\":\"zz\\\"47\\\\12/x&y\"}"}
{"level":"INFO","msg":"zz\"47\\12/x&y","msg":"fine"}
app-1 | {"level":"INFO","msg":"zz\"47\\12/x&y"}
{"level":"INFO","msg":"zz\"47\\12/x"}
{"level":"INFO","msg":"C:\\u00zz\\zz-4713"}
T
START='{"level":"INFO","msg":"fine"}' say secrets-json "$verdicts|holds the secret [^,;]*" proctor run --no-progress
sed 's/unparsed: allow/unparsed: allow, format: logfmt/' proctor/proctor.yaml >"$tmp/logfmt" && cp "$tmp/logfmt" proctor/proctor.yaml
written <<'T'
level=INFO msg="zz\"47\\12/x&y"
level=INFO msg="zz-\u00e9-4712"
level=INFO msg="zz-\xc3\xa9-4712"
level=ERROR msg="zz-\u00e9-4712"
level=INFO msg="fine \"quoted\""
T
START='level=INFO msg="zz\"47\\12/x&y"' say secrets-logfmt "$verdicts|outside every scenario|zz-[^ ]*" proctor run --no-progress
