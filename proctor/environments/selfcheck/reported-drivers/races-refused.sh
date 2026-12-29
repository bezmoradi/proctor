#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/races-lib.sh
export lines=12
said='^INVALID +[A-Z]+-[0-9]+|target \(app[^)]*\)|[^:]*with\.copies\[[0-9]\][^;(]*|copies\[[0-9]\][^;]*|\((POST|DELETE|GET) /[^)]*\)|RESULT: [A-Z]+'
after='- { id: after, do: app.request, identity: ana, with: { method: GET, path: "/orders/o-${run.id}" }, expect: { equal: { $.status: 200, $.body.id: "o-${run.id}" } } }'

copies() {
	races "$1" "${4:-}"
	scenario C-1 "$1" <<Y
$(order)
- { id: race, do: app.burst, identity: ana, with: { method: POST, path: "/orders/o-\${run.id}/pay", copies: [{}, $2] }, expect: { $3 } }
$after
Y
	commit base
	say "$1" "$said" proctor validate
}
both='equal: { "$.answers[0].status": 200, "$.answers[1].status": 200 }'
copies right '{ path: "/orders/o-${run.id}/cancel" }' "$both"
copies second-destroys '{ method: DELETE, path: /orders/fixed }' "$both"
copies second-declared '{ path: /purge }' "$both" ', policy: { destructive: [{ method: POST, path: /purge }] }'
copies second-unread '{ path: "/teams/t-${run.id}/notes" }' "$both"
copies second-unclaimed '{ path: "/orders/o-${run.id}/cancel" }' 'equal: { "$.answers[0].status": 200 }'
copies one-status '{ path: "/orders/o-${run.id}/cancel" }' 'count: { $.answers: { where: { status: 200 }, is: 1 } }'
copies unknown-person '{ identity: zoe }' "$both"
copies unsaved-person '{ identity: eve }' "$both"
copies variant '{ variant: expired }' "$both"
copies unknown-jar '{ on: nobody }' "$both"
copies unknown-method '{ method: FETCH }' "$both"
copies other-host '{ host: b.test }' "$both"
copies any-status '{ path: "/orders/o-${run.id}/cancel" }' 'equal: { "$.answers[0].status": 200 }, matches: { "$.answers[1].status": "[0-9]+" }'
copies two-statuses '{ path: "/orders/o-${run.id}/cancel" }' 'equal: { "$.answers[0].status": 200 }, matches: { "$.answers[1].status": "200|409" }'

races escaped ', policy: { destructive: [{ method: POST, path: "/purge/$${all}" }] }'
scenario E-1 escaped <<'Y'
- { id: race, do: app.burst, identity: ana, with: { method: POST, path: "/purge/$${all}", copies: 2 }, expect: { count: { $.answers: { where: { status: 200 }, is: 2 } } } }
Y
commit base
say escaped "$said" proctor validate

guarded() {
	races "$1"
	scenario G-1 "$1" <<Y
- { id: before, do: app.request, identity: ana, with: { method: GET, path: /orders/$2 }, expect: { equal: { \$.status: 200, \$.body.id: $2 } } }
- { id: before-a, do: app.request, identity: ana, with: { method: GET, path: /orders/a }, expect: { equal: { \$.status: 200, \$.body.id: a } } }
- { id: race, do: app.burst, identity: ana, with: { method: DELETE, path: /orders/a, copies: [{}, { path: /orders/b, identity: ben }] }, expect: { count: { \$.answers: { where: { status: 204 }, is: 2 } } } }
- { id: after-a, do: app.request, identity: ana, with: { method: GET, path: /orders/a }, expect: { equal: { \$.status: 404 }, absent: [\$.body.id] } }
- { id: after-b, do: app.request, identity: ana, with: { method: GET, path: /orders/b }, expect: { equal: { \$.status: 404 }, absent: [\$.body.id] } }
Y
	commit base
	say "$1" "$said" proctor validate
}
guarded both-guarded b
guarded first-guarded c

races cleanup
cat >>proctor/specs/a.yaml <<'Y'
  - id: G-2
    name: the cleanup removes two orders, and only one was looked at
    steps:
      - { id: before-a, do: app.request, identity: ana, with: { method: GET, path: /orders/a }, expect: { equal: { $.status: 404 }, absent: [$.body.id] } }
      - { id: fails, do: app.request, identity: ana, with: { method: POST, path: /orders, body: { id: "o-${run.id}" } }, expect: { equal: { $.status: 409 } }, save: { order: $.body.order } }
      - { id: after, do: app.request, identity: ana, with: { method: GET, path: "/orders/o-${run.id}" }, expect: { equal: { $.status: 404 }, absent: [$.body.id] } }
      - { id: before-b, do: app.request, identity: ana, with: { method: GET, path: /orders/b, headers: { X-After: "${order}" } }, expect: { equal: { $.status: 404 }, absent: [$.body.id] } }
    cleanup:
      - { id: both, do: app.burst, identity: ana, with: { method: DELETE, path: /orders/a, copies: [{}, { path: /orders/b }] }, expect: { count: { $.answers: { where: { status: 204 }, is: 2 } } } }
Y
commit base
say cleanup 'RESULT: [A-Z]+' proctor run --no-progress --report "$tmp/run.json"
python3 - "$tmp/run.json" <<'P'
import json, sys
steps = json.load(open(sys.argv[1]))["scenarios"][0]["steps"]
last = next(s for s in steps if s["id"] == "both")
print("cleanup:", last["result"], last.get("reason"), "nothing was sent" in last.get("message", ""))
P
