#!/bin/sh
tmp=$(mktemp -d) || exit 9
app=$PWD/proctor/environments/selfcheck/reported-runs/shown.py
. proctor/environments/selfcheck/reported-runs/lib.sh
repo shown
export TOKEN_ONE=token-of-one-0001 TOKEN_TWO=token-of-two-0002
python3 "$app" "$tmp" &
server=$!
trap 'kill "$server"; wait "$server" 2>/dev/null; rm -rf "$tmp"' EXIT
until_there "$tmp/port"
APP_PORT=$(cat "$tmp/port")
export APP_PORT

cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: A-1, name: one, steps: [{ id: read, do: api.request, identity: one, with: { method: GET, path: /me }, expect: { equal: { $.status: 200, $.body.id: u1 } } }] }
  - { id: A-2, name: two, steps: [{ id: look, do: cli.run, with: { command: look, args: ['1'] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }] }
  - { id: A-3, name: three, steps: [{ id: seed, do: api.request, identity: one, waive: { EXE-07: the server keeps nothing }, with: { method: POST, path: /seed }, expect: { equal: { $.status: 200, $.body.id: u1 } } }] }
Y
printf 'specifications:\n  - { id: a, path: specs/a.yaml, split: scenarios }\n' >proctor/manifest.yaml
cat >proctor/env/up.sh <<'U'
#!/bin/sh
token=TOKEN_ONE port=$APP_PORT
[ "$PROCTOR_INSTANCE" != 2 ] || token=TOKEN_TWO port=${SECOND_PORT:-$APP_PORT}
{
	echo "environment: review"
	echo "drivers: { api: { base_url: 'http://127.0.0.1:$port', ready_path: /ok, user_agent: 'shown-$PROCTOR_INSTANCE' } }"
	echo "identities: { one: { token_env: $token, values: { user_id: u1 } } }"
	[ -z "${LOGS:-}" ] || echo "app_logs: { file: '$PROCTOR_INSTANCE_DIR/log' }"
} >"$PROCTOR_INSTANCE_DIR/binding.yaml"
echo "{\"level\":\"INFO\",\"msg\":\"started with $TOKEN_ONE\"}" >"$PROCTOR_INSTANCE_DIR/log"
U

project() {
	cat >proctor/proctor.yaml <<Y
project: shown
manifest: manifest.yaml
drivers:
  api: { official: http }
  cli:
    official: cli
    policy:
      commands:
        look: { program: sh, args: [-c, '[ "\$1" != 2 ] || exec sleep 30; echo ok', look], kind: observe, targets: [items], extra_args: 1 }
identities: { one: { type: bearer } }
$1
environment: { up: env/up.sh, down: env/down.sh, instances: { max: 2 } }
Y
}

both() {
	lines=9
	say "$1" '^(ERROR|FAIL|INVALID|DIRTY) .*|^Readiness: .*|^RESULT: .*' proctor run --no-progress --instances 2 --ready-timeout 1s
	say "$1 --brief" '^PROCTOR .*|^RESULT: .*' proctor run --brief --instances 2 --ready-timeout 1s
}
shown() { both "$1" | sed "s/:$APP_PORT/:PORT/"; }

project ''
commit base
shown 'nothing wrong'
SECOND_PORT=1 shown 'not ready'
project 'invariants: [{ id: clean, do: api.request, identity: one, with: { method: GET, path: /slow }, timeout: 1s, expect: { equal: { $.status: 200, $.body.id: u1 } } }]'
shown invariant
: >"$tmp/broken"
project 'fixtures: { steps: [{ id: seed, do: api.request, identity: one, with: { method: POST, path: /seed }, expect: { equal: { $.status: 200, $.body.id: u1 } } }] }'
shown fixture
project 'identity_check: { path: /me, user_id: $.id, driver: api }'
shown identity
rm "$tmp/broken"
project 'app_logs: {}'
LOGS=1 shown log

project ''
to_full_file proctor run --no-progress --instances 1 2>"$tmp/said"
echo "the output can't be written: exit $?"
grep -o 'writing the output: .*\|the log of this run' "$tmp/said"
