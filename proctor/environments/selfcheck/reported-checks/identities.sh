#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo identities
cp "$here/proctor/environments/selfcheck/reported-checks/identities.py" proctor/env/app.py
cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
answer=none
[ "$PROCTOR_INSTANCE" != "$WRONG" ] || answer=wrong
python3 proctor/env/app.py "$d/port" "$answer" >/dev/null 2>&1 &
echo $! >"$d/pid"
n=0
while [ ! -f "$d/port" ]; do
	n=$((n + 1))
	[ "$n" -lt 100 ] || exit 1
	sleep 0.1
done
echo 'A_T=token-alice-0123456789' >"$PROCTOR_ENV_FILE"
cat >"$d/binding.yaml" <<B
environment: identities
drivers: { http: { base_url: "http://127.0.0.1:$(cat "$d/port")", ready_path: /, user_agent: proctor-selfcheck/0 } }
identities: { alice: { token_env: A_T, values: { user_id: alice } } }
B
S
cat >proctor/env/down.sh <<'S'
#!/bin/sh
[ ! -f "$PROCTOR_INSTANCE_DIR/pid" ] || kill "$(cat "$PROCTOR_INSTANCE_DIR/pid")" 2>/dev/null
exit 0
S
cat >proctor/proctor.yaml <<'Y'
project: reported-identities
manifest: manifest.yaml
drivers: { http: { official: http } }
identities: { alice: { type: bearer } }
identity_check: { path: /me, user_id: $.id }
environment: { up: env/up.sh, down: env/down.sh, instances: { max: 2 } }
Y
printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n  - { id: b, path: specs/b.yaml }\n' >proctor/manifest.yaml
for id in a b; do
	cat >proctor/specs/$id.yaml <<Y
scenarios:
  - id: S-$id
    name: reads something
    steps:
      - { id: read, do: http.request, identity: alice, with: { method: GET, path: /x }, expect: { equal: { \$.status: 200, \$.body.id: somebody-else } } }
Y
done
export WRONG
for WRONG in 1 2; do
	lines=3 say "wrong user on instance $WRONG, no answer on the other" 'answers as another user|RESULT: [A-Z]+' proctor run --instances 2 --no-progress
done
