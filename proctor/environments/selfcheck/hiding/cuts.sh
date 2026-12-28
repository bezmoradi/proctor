#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo cuts
cat >proctor/env/up.sh <<E
#!/bin/sh
d=\$PROCTOR_INSTANCE_DIR
python3 "$here/proctor/environments/selfcheck/hiding/echo.py" >"\$d/port" 2>"\$d/log" &
echo \$! >"\$d/pid"
n=0
until [ -s "\$d/port" ]; do
	n=\$((n + 1))
	[ "\$n" -lt 100 ] || { cat "\$d/log" >&2; exit 1; }
	sleep 0.1
done
printf 'ALICE_KEY=invented-key-1\n' >"\$PROCTOR_ENV_FILE"
printf 'environment: review\ndrivers: { app: { base_url: "http://127.0.0.1:%s", user_agent: proctor-selfcheck/0 } }\nidentities: { alice: { token_env: ALICE_KEY } }\n' "\$(cat "\$d/port")" >"\$d/binding.yaml"
E
printf '#!/bin/sh\nkill "$(cat "$PROCTOR_INSTANCE_DIR/pid")"\n' >proctor/env/down.sh
cat >proctor/proctor.yaml <<'Y'
project: cuts
manifest: manifest.yaml
drivers: { app: { official: http } }
environment: { up: env/up.sh, down: env/down.sh }
identities: { alice: { type: bearer } }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: CUT-1
    name: what is kept of cut and whole bodies
    transcript: true
    steps:
      - { id: cut, do: app.request, identity: alice, with: { method: GET, path: /cut }, expect: { equal: { $.status: 200, "$.headers['content-type'][0]": text/plain } } }
      - { id: many, do: app.burst, identity: alice, with: { method: GET, path: /cut, copies: 2 }, expect: { count: { $.answers: [{ where: { status: 200 }, is: 2 }] } } }
      - { id: whole, do: app.request, identity: alice, with: { method: GET, path: /whole }, expect: { equal: { $.status: 200 }, matches: { $.body_text: "x+invented-" } } }
      - { id: own, do: app.request, identity: alice, with: { method: GET, path: /own }, expect: { equal: { $.status: 200, $.body.text: ends in invented- } } }
      - id: invite
        do: app.request
        identity: alice
        with: { method: GET, path: /invite }
        expect: { equal: { $.status: 200, "$.headers['content-type'][0]": text/plain } }
        save: { invite: { from: "$.headers['x-invite'][0]", secret: true } }
  - id: CUT-2
    name: a claim that fails on a cut body
    steps:
      - { id: cut, do: app.request, identity: alice, with: { method: GET, path: /cut }, expect: { equal: { $.status: 200, $: nothing }, contains: { $.body_text: xx } } }
Y
commit base
proctor run --no-progress --received "$tmp/received" --json >"$tmp/run.json" 2>"$tmp/said"
echo "exit $?"
python3 - "$tmp/run.json" "$tmp/received/a/CUT-1.transcript.yaml" <<'P'
import json
import re
import sys

report, transcript = (open(name).read() for name in sys.argv[1:])


def starts(text):
    return re.findall(r"(?:invent|made-)[^\s\"\\]*", text) or "nothing"


for scenario in json.loads(report)["scenarios"]:
    for step in scenario["steps"]:
        print(f"{scenario['id']} {step['id']}: {step['result']}, the report shows {starts(json.dumps(step))}")
for step in re.split(r"^  - do: ", transcript, flags=re.M)[1:]:
    name = re.search(r'^    id: "(.*)"$', step, re.M)[1]
    print(f"{name}: the transcript shows {starts(step)}, cut {step.count('body_truncated: true')} times")
P
