#!/bin/sh
here=$(pwd)
. proctor/environments/selfcheck/reported-drivers/lib.sh
repo burst
cat >proctor/env/up.sh <<S
#!/bin/sh
d=\$PROCTOR_INSTANCE_DIR
python3 "$here/proctor/environments/selfcheck/reported-drivers/server.py" >"\$d/port" 2>"\$d/log" &
echo \$! >"\$d/pid"
n=0
until [ -s "\$d/port" ]; do
	n=\$((n + 1))
	[ "\$n" -lt 100 ] || { cat "\$d/log" >&2; exit 1; }
	sleep 0.1
done
printf 'environment: reported\ndrivers: { app: { base_url: "http://127.0.0.1:%s", user_agent: proctor-selfcheck/0 } }\n' "\$(cat "\$d/port")" >"\$d/binding.yaml"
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
scenario B-1 'every copy sends the jar, and the jar keeps every answer' <<'Y'
- { id: sign-in, do: app.request, identity: anonymous, as: browser, waive: { EXE-07: signing in is checked by the burst }, with: { method: POST, path: /in, body: { run: "${run.id}" } }, expect: { equal: { $.status: 200, $.body_text: in } } }
- { id: race, do: app.burst, identity: anonymous, on: browser, with: { method: GET, path: /race, copies: 3 }, expect: { count: { $.answers: [{ where: { status: 200, body_text: session=s1 }, is: 3 }] } } }
- { id: after, do: app.request, identity: anonymous, on: browser, with: { method: GET, path: /seen }, expect: { equal: { $.status: 200, $.body_text: "copy1=set; copy2=set; copy3=set; session=s1" } } }
Y
commit base
export lines=12
say burst '^(PASS|FAIL|ERROR|INVALID) +[A-Z]-[0-9]+|HND-[0-9]+|RESULT: [A-Z]+' proctor run --no-progress
proctor run --no-progress --json >"$tmp/run.json" 2>/dev/null
echo "requests with a hidden Cookie header: $(grep -c 'Cookie: \[hidden\]\\nUser-Agent' "$tmp/run.json"), shown: $(grep -cE '[^t]-?Cookie: [^[]' "$tmp/run.json")"
