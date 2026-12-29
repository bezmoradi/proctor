#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/races-lib.sh
races races-secrets
scenario S-1 'each copy is sent as its own user, and no credential is shown' <<'Y'
- { id: ana-in, do: app.request, identity: anonymous, as: ana_jar, waive: { EXE-07: the burst below checks the session, FIX-05: a session names its user }, with: { method: POST, path: /login, body: { user: ana } }, expect: { equal: { $.status: 200, $.body.user: ana } } }
- { id: ben-in, do: app.request, identity: anonymous, as: ben_jar, waive: { EXE-07: the burst below checks the session, FIX-05: a session names its user }, with: { method: POST, path: /login, body: { user: ben } }, expect: { equal: { $.status: 200, $.body.user: ben } } }
- { id: token, do: app.request, identity: anonymous, waive: { EXE-07: the burst below checks the token }, with: { method: POST, path: /token }, expect: { equal: { $.status: 201 }, present: [$.body.token] }, save: { key: { from: $.body.token, secret: true, credential_for: eve } } }
- id: who
  do: app.burst
  identity: anonymous
  with: { method: GET, path: /me, copies: [{ identity: ana }, { identity: ben }, { identity: eve }, { on: ana_jar }, { on: ben_jar }, {}] }
  expect:
    equal:
      "$.answers[0].status": 200
      "$.answers[1].status": 200
      "$.answers[2].status": 200
      "$.answers[3].status": 200
      "$.answers[4].status": 200
      "$.answers[5].status": 200
      "$.answers[0].body.user": ana
      "$.answers[1].body.user": ben
      "$.answers[2].body.user": eve
      "$.answers[3].body.user": ana
      "$.answers[4].body.user": ben
      "$.answers[5].body.user": EXPECTED
Y
sed 's/EXPECTED/null/' proctor/specs/a.yaml >proctor/specs/b.yaml && mv proctor/specs/b.yaml proctor/specs/a.yaml
commit base
export lines=12
said='^(PASS|FAIL|ERROR) +[A-Z]-[0-9]+|^INVALID +[A-Z]+-[0-9]+|RESULT: [A-Z]+'
shown() {
	cat "$tmp/run.json" "$tmp/said" >"$tmp/all"
	for word in token-ana token-ben minted-eve cookie-ana cookie-ben; do
		printf '%s %s times, ' "$word" "$(grep -c "$word" "$tmp/all")"
	done
	echo "[redacted] shown: $(grep -q 'Bearer \[redacted\]' "$tmp/all" && echo yes || echo no)"
}
say passes "$said" proctor run --no-progress --report "$tmp/run.json"
bursts
shown
sed 's/user": null/user": ana/' proctor/specs/a.yaml >proctor/specs/b.yaml && mv proctor/specs/b.yaml proctor/specs/a.yaml
commit wrong
say fails '^(PASS|FAIL|ERROR) +[A-Z]-[0-9]+|^INVALID +[A-Z]+-[0-9]+|RESULT: [A-Z]+' proctor run --no-progress --report "$tmp/run.json"
shown
