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
scenario D-3 'a new user races two others' <<'Y'
- { id: key, do: app.request, identity: anonymous, waive: { EXE-07: the burst below checks the token }, with: { method: POST, path: /token }, expect: { equal: { $.status: 201 }, present: [$.body.token] }, save: { key: { from: $.body.token, secret: true, credential_for: eve } } }
- { id: three, do: app.burst, identity: ana, with: { method: POST, path: "/orders/o-${run.id}/pay", copies: [{}, { identity: eve }, { body: { by: c }, identity: ben }] }, waive: { EXE-07: only proctor diff reads this one }, expect: { equal: { "$.answers[0].status": 404, "$.answers[1].status": 404, "$.answers[2].status": 404 } } }
Y
commit base
cp proctor/proctor.yaml "$tmp/proctor.yaml"
cp proctor/specs/a.yaml "$tmp/a.yaml"

change() {
	sed "$2" "$tmp/a.yaml" >proctor/specs/a.yaml
	git diff --quiet && { echo "$1: the edit changed nothing"; return; }
	compared "$1"
}
compared() {
	say "$1" 'changed action|[a-z_]+_(changed|removed|weakened).*: identity [^:]*: [^,;]* now acts|with.copies[^,]*, which acted as [a-z]*, was removed|[a-z_]+_(changed|removed|weakened)|copies\":[^|]*|RESULT: [A-Z]+' proctor diff --base HEAD --working-tree
}
change removed-copy '/^ *- {}$/d'
change other-person 's/, identity: ben }/, identity: ana }/'
change no-person 's/, identity: ben//'
change other-path 's#/cancel"#/pay"#'
change other-method 's/cancel", identity: ben }/cancel", identity: ben, method: PUT }/'
change other-reader 's/{ identity: ben }/{ identity: ana }/'
change minted-person 's/{ identity: eve }/{ identity: ana }/'
change no-minted-person 's/{ identity: eve }/{}/'
change removed-person 's/, { body: { by: c }, identity: ben }\]/]/'
change number 's/\[{}, { identity: eve }, { body: { by: c }, identity: ben }\]/3/'
change moved 's/\[{}, { identity: eve }, { body: { by: c }, identity: ben }\]/[{ body: { by: c }, identity: ben }, {}, { identity: eve }]/'
change moved-and-other-person 's/\[{}, { identity: eve }, { body: { by: c }, identity: ben }\]/[{ body: { by: c }, identity: ana }, {}, { identity: eve }]/'
sed 's/identity: ben/identity: bob/' "$tmp/a.yaml" >proctor/specs/a.yaml
sed 's/ben: /bob: /' "$tmp/proctor.yaml" >proctor/proctor.yaml
say renamed '[0-9]+ weakenings?, [0-9]+ changed actions? or expectations?' proctor diff --base HEAD --working-tree --brief
sed 's/by: c }, identity: ben/by: c }, identity: bob/' "$tmp/a.yaml" >proctor/specs/a.yaml
sed 's/ben: /bob: { type: bearer }, &/' "$tmp/proctor.yaml" >proctor/proctor.yaml
compared renamed-in-one
