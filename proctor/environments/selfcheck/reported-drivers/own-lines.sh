#!/bin/sh
here=$(pwd)
. proctor/environments/selfcheck/reported-drivers/lib.sh
repo own-lines
cp "$here/proctor/environments/selfcheck/reported-drivers/own-lines.py" proctor/env/app.py
cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
python3 proctor/env/app.py "$d/started" 2>"$d/log" &
echo $! >"$d/pid"
n=0
until [ -s "$d/started" ]; do
	n=$((n + 1))
	[ "$n" -lt 100 ] || { cat "$d/log" >&2; exit 1; }
	sleep 0.1
done
printf 'environment: reported\ndrivers: { app: { base_url: "http://127.0.0.1:%s", user_agent: proctor-selfcheck/0 } }\n' "$(cat "$d/started")" >"$d/binding.yaml"
S
printf '#!/bin/sh\nkill "$(cat "$PROCTOR_INSTANCE_DIR/pid")"\n' >proctor/env/down.sh
cat >proctor/proctor.yaml <<'Y'
project: reported-drivers
manifest: manifest.yaml
drivers: { app: { official: http } }
environment: { up: env/up.sh, down: env/down.sh }
identities: { anonymous: { type: none } }
Y
echo 'scenarios:' >proctor/specs/a.yaml
scenario L-1 'no copy of a burst takes the connection an earlier request left open' <<'Y'
- { id: first, do: app.request, identity: anonymous, with: { method: GET, path: /a }, expect: { equal: { $.status: 200 }, present: [$.body.line] }, save: { open: $.body.line } }
- { id: race, do: app.burst, identity: anonymous, with: { method: GET, path: /a, copies: 3 }, expect: { count: { $.answers: { where: { status: 200 }, is: 3 } }, none: { $.answers: { body.line: "${open}" } } } }
Y
commit base
export lines=4
say own-lines '^(PASS|FAIL|ERROR) +[A-Z]-[0-9]+|^INVALID +[A-Z]+-[0-9]+|RESULT: [A-Z]+' proctor run --no-progress
