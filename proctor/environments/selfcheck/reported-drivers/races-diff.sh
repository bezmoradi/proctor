#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/races-lib.sh
export lines=14
races races-diff
scenario D-1 'an order is paid or cancelled' <<Y
$(order)
- id: race
  do: app.burst
  identity: ana
  with:
    method: POST
    path: "/orders/o-\${run.id}/pay"
    copies:
      - { body: { by: a } }
      - { path: "/orders/o-\${run.id}/cancel", identity: ben }
      - {}
  expect: { equal: { "\$.answers[0].status": 200, "\$.answers[1].status": 409, "\$.answers[2].status": 409 } }
- { id: after, do: app.request, identity: ana, with: { method: GET, path: "/orders/o-\${run.id}" }, expect: { equal: { \$.status: 200, \$.body.id: "o-\${run.id}" } } }
Y
scenario D-2 'two people look at once' <<'Y'
- { id: look, do: app.burst, identity: ana, with: { method: GET, path: /me, copies: [{}, { identity: ben }] }, expect: { equal: { "$.answers[0].status": 200, "$.answers[1].status": 200 } } }
Y
commit base
cp proctor/specs/a.yaml "$tmp/a.yaml"

change() {
	sed "$2" "$tmp/a.yaml" >proctor/specs/a.yaml
	git diff --quiet && { echo "$1: the edit changed nothing"; return; }
	say "$1" 'changed action|[a-z_]+_(changed|removed|weakened)|copies[^|]*|RESULT: [A-Z]+' proctor diff --base HEAD --working-tree
}
change removed-copy '/^ *- {}$/d'
change other-person 's/, identity: ben }/, identity: ana }/'
change no-person 's/, identity: ben//'
change other-path 's#/cancel"#/pay"#'
change other-method 's/cancel", identity: ben }/cancel", identity: ben, method: PUT }/'
change other-reader 's/{ identity: ben }/{ identity: ana }/'
