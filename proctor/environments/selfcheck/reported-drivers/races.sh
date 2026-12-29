#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/races-lib.sh
races races
scenario R-1 'an order is paid or cancelled, never both' <<Y
$(order)
- id: race
  do: app.burst
  identity: ana
  with: { method: POST, path: "/orders/o-\${run.id}/pay", copies: [{}, { path: "/orders/o-\${run.id}/cancel" }] }
  expect: { count: { \$.answers: [{ where: { status: 200 }, is: 1 }, { where: { status: 409 }, is: 1 }] } }
- { id: after, do: app.request, identity: ana, with: { method: GET, path: "/orders/o-\${run.id}" }, expect: { equal: { \$.status: 200, \$.body.id: "o-\${run.id}" } } }
Y
scenario R-2 'nothing a removed member wrote stays, however the two requests meet' <<Y
$(team)
- id: race
  do: app.burst
  identity: ana
  with:
    method: DELETE
    path: "/teams/t-\${run.id}/members/ben"
    copies: [{}, { method: POST, path: "/teams/t-\${run.id}/notes", identity: ben, body: { text: hello } }]
  expect: { equal: { "\$.answers[0].status": 204 }, matches: { "\$.answers[1].status": "201|403" } }
- { id: after, do: app.request, identity: ana, with: { method: GET, path: "/teams/t-\${run.id}" }, expect: { equal: { \$.status: 200, \$.body.id: "t-\${run.id}", \$.body.members: [], \$.body.notes: [] } } }
Y
scenario R-3 'a slash in a saved value stays inside the one part of a path a copy gives' <<Y
- { id: order, do: app.request, identity: ana, with: { method: POST, path: /orders, body: { id: "a/\${run.id}" } }, expect: { equal: { \$.status: 201, \$.body.paid: false } }, save: { order: \$.body.id } }
- id: read
  do: app.burst
  identity: ana
  with: { method: GET, path: /me, copies: [{}, { path: "/orders/\${order}" }] }
  expect: { equal: { "\$.answers[0].status": 200, "\$.answers[1].status": 200, "\$.answers[1].body.id": "\${order}" } }
- { id: after, do: app.request, identity: ana, with: { method: GET, path: "/orders/\${order}" }, expect: { equal: { \$.status: 200, \$.body.id: "\${order}" } } }
Y
commit base
export lines=12
said='^(PASS|FAIL|ERROR) +[A-Z]-[0-9]+|^INVALID +[A-Z]+-[0-9]+|\$\.body\.notes: value differs.*|RESULT: [A-Z]+'
for MODE in right broken; do
	export MODE
	say "$MODE" "$said" proctor run --no-progress --report "$tmp/run.json"
done
bursts
