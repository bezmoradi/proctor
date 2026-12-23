#!/bin/sh
here=$(pwd)
dir=proctor/environments/selfcheck/review
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
app() {
	cp "$here/$dir/app.py" proctor/env/app.py
	cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
python3 proctor/env/app.py "$d/port" "${MODE:-ok}" >/dev/null 2>&1 &
echo $! >"$d/pid"
n=0
while [ ! -f "$d/port" ]; do
	n=$((n + 1))
	[ "$n" -lt 100 ] || exit 1
	sleep 0.1
done
export PORT
PORT=$(cat "$d/port")
printf 'A_T=token-%s-0123456789\nB_T=token-%s-9876543210\n' "${A:-alice}" "${B:-bob}" >"$PROCTOR_ENV_FILE"
sh proctor/env/binding.sh >"$d/binding.yaml"
S
	cat >proctor/env/down.sh <<'S'
#!/bin/sh
[ ! -f "$PROCTOR_INSTANCE_DIR/pid" ] || kill "$(cat "$PROCTOR_INSTANCE_DIR/pid")" 2>/dev/null
exit 0
S
}

repo identity
app
cat >proctor/proctor.yaml <<'Y'
project: review-identity
manifest: manifest.yaml
drivers: { http: { official: http } }
identities: { alice: { type: bearer }, bob: { type: bearer } }
identity_check: { path: /me, user_id: $.id }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/env/binding.sh <<'S'
cat <<B
environment: review
drivers: { http: { base_url: "http://127.0.0.1:$PORT", ready_path: /, user_agent: proctor-selfcheck/0 } }
identities:
  alice: { token_env: A_T, values: { user_id: ${A_ID:-alice} } }
  bob: { token_env: ${B_TOKEN:-B_T}, values: { ${B_KEY:-user_id}: ${B_ID:-bob} } }
B
S
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: I-1
    name: each user is signed in
    steps:
      - { id: a, do: http.request, identity: alice, with: { method: GET, path: /x }, expect: { equal: { $.status: 200, $.body.signed: true } } }
      - { id: b, do: http.request, identity: bob, with: { method: GET, path: /x }, expect: { equal: { $.status: 200, $.body.signed: true } } }
Y
texts='user_id_mismatch|unexpected_status|identity_check_failed|send the same credential|have the same user_id value|AUTH-0[0-9]|RESULT: [A-Z]+'
export lines=9
say same 'RESULT: [A-Z]+' proctor run --no-progress
A=bob B=alice say swapped "$texts" proctor run --no-progress
B=nobody say refused "$texts" proctor run --no-progress
B_TOKEN=A_T say one-token "$texts" proctor run --no-progress
B_ID=alice say one-user "$texts" proctor run --no-progress
B_KEY=name say no-user "$texts|needs? values.user_id[^;:]*" proctor run --no-progress

repo fixtures
app
cat >proctor/proctor.yaml <<'Y'
project: review-fixtures
manifest: manifest.yaml
drivers: { http: { official: http } }
identities: { anonymous: { type: none }, eve: { type: bearer, minted: true } }
environment: { up: env/up.sh, down: env/down.sh }
fixtures:
  steps:
    - id: signin
      do: http.request
      identity: anonymous
      with: { method: POST, path: /token, body: {} }
      expect: { equal: { $.status: 201 } }
      save: { tok: { from: $.body.token, secret: true, credential_for: eve } }
  refresh: { before_expiry: 1m }
Y
cat >proctor/env/binding.sh <<'S'
echo "environment: review"
echo "drivers: { http: { base_url: \"http://127.0.0.1:$PORT\", ready_path: /, user_agent: proctor-selfcheck/0 } }"
S
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: X-0
    name: anyone may sign in
    steps:
      - { id: p, do: http.request, identity: anonymous, waive: { EXE-07: "this app keeps nothing a read could show" }, with: { method: POST, path: /token, body: {} }, expect: { equal: { $.status: 201 }, matches: { $.body.token: "[A-Za-z0-9_.-]+" } } }
      - { id: g, do: http.request, identity: anonymous, with: { method: GET, path: /x }, expect: { equal: { $.status: 200, $.body.signed: false } } }
  - id: X-1
    name: eve is signed in
    steps: [{ id: s, do: http.request, identity: eve, with: { method: GET, path: /x }, expect: { equal: { $.status: 200, $.body.signed: true } } }]
  - id: X-2
    name: eve is still signed in
    steps: [{ id: s, do: http.request, identity: eve, with: { method: GET, path: /x }, expect: { equal: { $.status: 200, $.body.signed: true } } }]
Y
texts='^Fixtures: +[A-Z]+|refreshed [0-9]+ times|fixture_(refresh_)?failed|RESULT: [A-Z]+'
say fixtures "$texts" proctor run --no-progress
MODE=fail say fixtures-fail "$texts" proctor run --no-progress
MODE=refresh say fixtures-refresh "$texts" proctor run --no-progress

repo restart
mkdir -p proctor/drivers/reader
sed -e "s#^CRASH = .*#CRASH = '$tmp/crash'#" -e "s#^DOWN = .*#DOWN = '$tmp/down'#" "$here/$dir/reader.py" >proctor/drivers/reader/driver.py
cat >proctor/proctor.yaml <<'Y'
project: review-restart
manifest: manifest.yaml
drivers:
  reader: { command: [python3, driver.py], operations: { read: observe }, policy: {} }
  cli:
    official: cli
    policy:
      commands:
        arm: { program: sh, args: [-c, ': >"$HOLDER_CRASH"; echo armed'], kind: observe, env: [HOLDER_CRASH] }
        ok: { program: echo, args: [ok], kind: observe }
environment: { up: env/up.sh, down: env/down.sh }
invariants:
  - { id: alive, do: reader.read, with: { what: hi }, expect: { equal: { $.said: hi } } }
Y
cat >proctor/env/up.sh <<S
#!/bin/sh
printf 'environment: review\ndrivers: { cli: { values: { HOLDER_CRASH: "$tmp/crash" } } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: B-1
    name: the invariant's driver crashes after this one
    steps: [{ id: s, do: cli.run, with: { command: arm }, expect: { equal: { $.exit_code: 0, $.stdout_text: "armed\n" } } }]
  - id: B-2
    name: only reads through another driver
    steps: [{ id: s, do: cli.run, with: { command: ok }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }]
Y
say restart '^(PASS|FAIL|ERROR|INVALID) +B-[0-9]|\((invariant_error|left_state_behind|driver_failed|driver_stopped)\)|environment dirty|RESULT: [A-Z]+' proctor run --no-progress

repo broken
app
cat >proctor/proctor.yaml <<'Y'
project: review-broken
manifest: manifest.yaml
drivers: { http: { official: http } }
identities: { anonymous: { type: none } }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/env/binding.sh <<'S'
echo "environment: review"
echo "drivers: { http: { base_url: \"http://127.0.0.1:$PORT\", ready_path: /, user_agent: proctor-selfcheck/0 } }"
S
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: J-1
    name: a body that says it is JSON and isn't
    steps: [{ id: s, do: http.request, identity: anonymous, with: { method: GET, path: /broken }, expect: { equal: { $.status: 404 }, absent: [$.body.error] } }]
Y
say broken-body '^(PASS|FAIL|ERROR) +J-[0-9]|HTTP-10|RESULT: [A-Z]+' proctor run --no-progress
