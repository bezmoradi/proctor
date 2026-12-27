#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
bin=$(dirname "$(command -v proctor)")
export lines=40
verdicts='^(PASS|FAIL|ERROR) +[A-Z]-[0-9]+'

receiver() {
	mkdir proctor/bin
	cp "$here/proctor/environments/selfcheck/review/export.py" proctor/bin/export.py
	cat >proctor/env/up.sh <<U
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
printf 'K=zz-4712-abc\nEMPTY_SERVICE=\n' >"\$PROCTOR_ENV_FILE"
$1
U
	printf '#!/bin/sh\nkill "$(cat "$PROCTOR_INSTANCE_DIR/pid")"\n' >proctor/env/down.sh
}
export_command='export: { program: sh, args: [-c, "exec python3 proctor/bin/export.py \"$(cat \"${instance.dir}/endpoint\")\" \"$@\"", export], kind: observe, extra_args: 4 }'

repo reads
cat >proctor/proctor.yaml <<Y
project: review-telemetry
manifest: manifest.yaml
secrets: [key]
drivers:
  otel: { official: otel }
  cli:
    official: cli
    policy:
      commands:
        $export_command
        blank: { program: sh, args: [-c, 'echo "{\"text\":\"\",\"ok\":true}"'], kind: observe }
environment: { up: env/up.sh, down: env/down.sh }
Y
receiver 'printf "environment: review\nsecrets: { key: { env: K } }\ndrivers: { otel: { endpoint: \"%s\" } }\n" "$e" >"$d/binding.yaml"'
echo 'scenarios:' >proctor/specs/a.yaml
sent() {
	id=$1 path=$2 extra=$3
	printf "  - id: %s\n    name: %s\n    steps:\n      - { id: send, do: cli.run, with: { command: export, args: [%s, json, boom, '%s'] }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: \"200\\\\n\" } } }\n" "$id" "$id" "$path" "$extra" >>proctor/specs/a.yaml
	cat >>proctor/specs/a.yaml
}
trace=5b8efff798038103d269b63381000000
span() { printf '{"span":{"traceId":"%s","traceState":"%s"%s}%s}' "$1" "$2" "$3" "$4"; }
hidden=enotNDcxMi1hYmM=
sent S-1 /v1/traces "$(span ${trace%0}1 '' ',"attributes":[{"key":"raw","value":{"bytesValue":"'$hidden'"}}]' '')" <<Y
      - { id: read, do: otel.spans, with: { trace_id: ${trace%0}1 }, expect: { equal: { \$.count: 1 } } }
Y
sent S-2 /v1/traces "$(span ${trace%0}2 '' '' ',"scope":{"name":"s","attributes":[["key",{"stringValue":"zz-4712-abc"}]]}')" <<Y
      - { id: read, do: otel.spans, with: { trace_id: ${trace%0}2 }, expect: { equal: { \$.count: 1 } } }
Y
sent S-3 /v1/traces "$(span ${trace%0}3 '' '' ',"scope":{"name":"s","version":"zz-4712-abc"}')" <<Y
      - { id: read, do: otel.spans, with: { trace_id: ${trace%0}3 }, expect: { equal: { \$.count: 1 } } }
Y
sent S-4 /v1/traces "$(span ${trace%0}4 'k=zz-4712-abc' '' '')" <<Y
      - { id: read, do: otel.spans, with: { trace_id: ${trace%0}4 }, expect: { equal: { \$.count: 1 } } }
Y
sent S-5 /v1/traces "$(span ${trace%0}5 '' ',"attributes":[{"key":"a.b","value":{"stringValue":"zz-4712-abc"}},{"key":"a","value":{"kvlistValue":{"values":[{"key":"b","value":{"stringValue":"fine"}}]}}}]' '')" <<Y
      - { id: read, do: otel.spans, with: { trace_id: ${trace%0}5 }, expect: { equal: { \$.count: 1 } } }
Y
empty() {
	cat >>proctor/specs/a.yaml <<Y
  - id: $1
    name: $1
    steps:
      - { id: blank, do: cli.run, with: { command: blank }, save: { kind: \$.stdout_json.text }, expect: { equal: { \$.exit_code: 0, \$.stdout_json.ok: true } } }
      - { id: read, do: otel.$2, with: { attributes: { case: "\${run.id}" }, $3 }, expect: { equal: { \$.count: 2 } } }
Y
}
empty E-1 logs 'body_contains: "${kind}"'
empty E-2 logs 'attribute_contains: { case: "${kind}" }'
severity() {
	sent "$1" /v1/logs '{"record":{"severityNumber":0,"severityText":"'"$2"'","attributes":[["case",{"stringValue":"'"$1"'-${run.id}"}]]}}' <<Y
      - { id: read, do: otel.logs, with: { severity_at_least: ERROR, attributes: { case: "$1-\${run.id}" } }, expect: { equal: { \$.count: $3 } } }
Y
}
severity V-1 CRITICAL 0
severity V-2 error 1
severity V-3 info 0
severity V-4 '' 0
say reads "$verdicts|holds the secret [^,;]*|[a-z_.]+ is empty after inserting saved values|severity_at_least left out [^;]*" proctor run --no-progress
echo 'scenarios:' >proctor/specs/a.yaml
sent S-6 /v1/traces "$(span ${trace%0}6 'k=v' ',"attributes":[{"key":"password","value":{"kvlistValue":{"values":[{"key":"value","value":{"stringValue":"x"}}]}}},{"key":"items","value":{"arrayValue":{"values":[{"kvlistValue":{"values":[{"key":"token","value":{"stringValue":"y"}}]}}]}}},{"key":"none","value":{"kvlistValue":{}}}]' ',"scope":{"name":"s","version":"1.2","attributes":[["team",{"stringValue":"core"}]]}')" <<Y
      - { id: read, do: otel.spans, with: { trace_id: ${trace%0}6 }, expect: { equal: { \$.count: 1, "\$.spans[0].scope_version": "1.2", "\$.spans[0].scope_attributes.team": core, "\$.spans[0].trace_state": k=v, "\$.spans[0].attributes.none": {}, \$.attribute_keys: [items, items.token, none, password, password.value, service.name, team] } } }
Y
sent L-1 /v1/logs '{"resource":[["case",{"stringValue":"L-1"}]],"records":[{"traceId":"00000000000000000000000000000000","spanId":"0000000000000000","attributes":[{"key":"case","value":{"stringValue":"${run.id}"}}],"droppedAttributesCount":3},{"traceId":"-","attributes":[{"key":"case","value":{"stringValue":"${run.id}"}}]}]}' <<'Y'
      - { id: read, do: otel.logs, with: { attributes: { case: "${run.id}" } }, expect: { equal: { $.count: 2, "$.logs[0].trace_id": "", "$.logs[0].span_id": "", "$.logs[0].dropped.attributes": 3, "$.logs[1].trace_id": "" } } }
Y
sed '/ blank: /d' proctor/proctor.yaml >"$tmp/fields" && cp "$tmp/fields" proctor/proctor.yaml
say fields "$verdicts|EXE-11" proctor run --no-progress

repo app
cat >proctor/proctor.yaml <<Y
project: review-app
manifest: manifest.yaml
secrets: [key]
app_logs: { flush_wait: 50ms }
drivers:
  cli:
    official: cli
    policy:
      commands:
        $export_command
environment: { up: env/up.sh, down: env/down.sh }
Y
receiver 'printf "environment: review\nsecrets: { key: { env: K } }\napp_logs: { otel: \"%s\" }\n" "$e" >"$d/binding.yaml"'
echo 'scenarios:' >proctor/specs/a.yaml
info='"severityNumber":9,"severityText":"INFO"'
sent A-1 /v1/logs '{"record":{'"$info"',"attributes":[["raw",{"bytesValue":"'$hidden'"}]]}}' </dev/null
sent A-2 /v1/logs '{"record":{'"$info"'},"scope":{"name":"s","attributes":[["key",{"stringValue":"zz-4712-abc"}]]}}' </dev/null
sent A-3 /v1/logs '{"record":{'"$info"'},"resource":[["key",{"stringValue":"zz-4712-abc"}]]}' </dev/null
sent A-4 /v1/logs '{"record":{'"$info"',"eventName":"zz-4712-abc"}}' </dev/null
sent A-5 /v1/logs '{"record":{'"$info"'}}' </dev/null
say app "$verdicts|holds the secret [^,;]*" proctor run --no-progress

repo tail
cat >proctor/proctor.yaml <<'Y'
project: review-tail
manifest: manifest.yaml
app_logs: { format: logfmt, flush_wait: 400ms }
drivers:
  cli:
    official: cli
    policy:
      commands:
        start: { program: sh, args: [-c, 'printf "level=ERROR msg=first" >>"${instance.dir}/app.log"; perl -MPOSIX -e "POSIX::setsid() > 0 or die; exec @ARGV or die" sh -c "sleep $1; echo Half >>\"${instance.dir}/app.log\"" >/dev/null 2>&1 & sleep 0.1; echo started', start], kind: observe, extra_args: 1 }
        idle: { program: sh, args: [-c, 'sleep 1; echo rested'], kind: observe }
environment: { up: env/up.sh, down: env/down.sh }
Y
printf '#!/bin/sh\necho "level=INFO msg=up" >"$PROCTOR_INSTANCE_DIR/app.log"\nprintf "environment: review\\napp_logs: { file: \\"%%s/app.log\\" }\\n" "$PROCTOR_INSTANCE_DIR" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' >proctor/env/up.sh
for pause in 0.6 1.4; do
	cat >proctor/specs/a.yaml <<Y
scenarios:
  - { id: T-1, name: one, steps: [{ id: s, do: cli.run, with: { command: start, args: ["$pause"] }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: "started\\n" } } }] }
  - { id: T-2, name: two, steps: [{ id: s, do: cli.run, with: { command: idle }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: "rested\\n" } } }] }
Y
	say "tail-$pause" "$verdicts|level=ERROR msg=[a-zA-Z]*|app_logs_[a-z]*" proctor run --no-progress
done
