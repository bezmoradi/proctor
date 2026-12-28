#!/bin/sh
script=$PWD/proctor/environments/selfcheck/reported-drivers/seq.py
. proctor/environments/selfcheck/reported-drivers/lib.sh
vendor seq '' a ''
sed 's/^relations:/  lines: { official: fake, policy: { mode: custom } }\n&/' proctor/proctor.yaml >"$tmp/x" && cp "$tmp/x" proctor/proctor.yaml
sed 's#^p=.*#&\nprintf "{\\"to\\":\\"one\\"}\\n{\\"to\\":\\"two\\"}\\n" >"$d/lines.jsonl"#; s#}, vendor:#}, lines: { file: \\"$d/lines.jsonl\\" }, vendor:#' proctor/env/up.sh >"$tmp/x" && cp "$tmp/x" proctor/env/up.sh
echo 'scenarios:' >proctor/specs/a.yaml
sent='- { id: call, do: app.request, identity: anonymous, with: { method: POST, path: /a, body: { run: "${run.id}" } }, expect: { equal: { $.status: 200, $.body.ok: a } } }
- { id: got, do: vendor.received, with: { where: { $.body.run: "${run.id}" } }, expect: { equal: { $.count: 1 } }, save: { seq: "$.entries[0].seq" } }'
scenario S-1 'the entry is there' <<Y
$sent
- { id: read, do: vendor.received, with: { where: { \$.seq: "\${seq}", \$.body.run: "\${run.id}" } }, expect: { equal: { \$.count: 1 } } }
Y
scenario S-2 'a claim that the entry is not there' <<Y
$sent
- { id: read, do: vendor.received, with: { where: { \$.seq: "\${seq}" } }, expect: { equal: { \$.count: 0 } } }
Y
scenario S-3 'the second line of a file' <<'Y'
- { id: read, do: lines.received, with: { where: { $.seq: 2 } }, expect: { equal: { $.count: 1, "$.entries[0].to": two } } }
Y
commit base
lines=9
say run '^(PASS|FAIL|ERROR|INVALID) +[A-Z]-[0-9]+|^RESULT: [A-Z]+' proctor run --no-progress
python3 -B -E -s "$script" "$bin/proctor-sim" "$tmp"
