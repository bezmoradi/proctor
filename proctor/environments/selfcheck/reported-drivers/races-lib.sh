#!/bin/sh
here=$(pwd)
. proctor/environments/selfcheck/reported-drivers/lib.sh

races() {
	repo "$1"
	cp "$here/proctor/environments/selfcheck/reported-drivers/races.py" proctor/env/app.py
	cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
python3 proctor/env/app.py "$d/started" "${MODE:-right}" 2>"$d/log" &
echo $! >"$d/pid"
n=0
until [ -s "$d/started" ]; do
	n=$((n + 1))
	[ "$n" -lt 100 ] || { cat "$d/log" >&2; exit 1; }
	sleep 0.1
done
printf 'A_T=token-ana-0123456789\nB_T=token-ben-9876543210\n' >"$PROCTOR_ENV_FILE"
cat >"$d/binding.yaml" <<B
environment: reported
drivers: { app: { base_url: "http://127.0.0.1:$(cat "$d/started")", user_agent: proctor-selfcheck/0 } }
identities: { ana: { token_env: A_T }, ben: { token_env: B_T } }
B
S
	printf '#!/bin/sh\nkill "$(cat "$PROCTOR_INSTANCE_DIR/pid")"\n' >proctor/env/down.sh
	cat >proctor/proctor.yaml <<Y
project: reported-drivers
manifest: manifest.yaml
${3:-}
drivers: { app: { official: http${2:-} } }
environment: { up: env/up.sh, down: env/down.sh }
identities: { anonymous: { type: none }, ana: { type: bearer }, ben: { type: bearer }, eve: { type: bearer, minted: true } }
Y
	echo 'scenarios:' >proctor/specs/a.yaml
}

order() {
	cat <<'Y'
- { id: order, do: app.request, identity: ana, with: { method: POST, path: /orders, body: { id: "o-${run.id}" } }, expect: { equal: { $.status: 201, $.body.paid: false } } }
Y
}

team() {
	cat <<'Y'
- { id: team, do: app.request, identity: ana, with: { method: POST, path: /teams, body: { id: "t-${run.id}" } }, expect: { equal: { $.status: 201, $.body.members: [ben] } } }
Y
}

bursts() {
	python3 -c 'import json, sys; [print("  " + st["action"]["summary"]) for sc in json.load(open(sys.argv[1]))["scenarios"] for st in sc["steps"] if st["id"] in ("race", "who")]' "$tmp/run.json" |
		sed -E 's/([ot])-[0-9a-z]{8,}/\1-ID/g'
}
