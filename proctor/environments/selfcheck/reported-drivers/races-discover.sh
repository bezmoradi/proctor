#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/races-lib.sh
export lines=6

campaign() {
	races "$1" '' 'discovery: discovery.yaml'
	cat >>proctor/specs/a.yaml <<Y
  - id: T-1
    name: a member writes while others use the team
    setup:
      - { id: team, do: app.request, identity: ana, with: { method: POST, path: /teams, body: { id: "t-\${run.id}" } }, expect: { equal: { \$.status: 201 } } }
    steps:
      - { id: write, do: app.burst, identity: ben, with: { method: POST, path: "/teams/t-\${run.id}/notes", copies: $2 }, expect: { equal: { "\$.answers[0].status": 201, "\$.answers[1].status": $3 } } }
      - { id: read, do: app.request, identity: ana, with: { method: GET, path: "/teams/t-\${run.id}" }, expect: { equal: { \$.status: 200, \$.body.id: "t-\${run.id}" } } }
    cleanup:
      - { id: gone, do: app.request, identity: ana, with: { method: DELETE, path: "/teams/t-\${run.id}" }, expect: { equal: { \$.status: 204 } } }
Y
	cat >proctor/discovery.yaml <<Y
version: 1
seeds: [1]
budget: { cases: 20, wall: 1m, shrink: 0 }
sequences:
  - id: writes
    from: T-1
    operations: [write, read]
    length: { min: 1, max: 3 }
$4
Y
	commit base
	say "$1" 'DSC-[0-9]+|sends different requests at once|FIX-[0-9]+|EXE-[0-9]+|RESULT: [A-Z ]*[A-Z]' proctor validate
	say "$1" 'executed [0-9]+|[0-9]+ passed|RESULT: [A-Z ]*[A-Z]' proctor discover
}
two='[{ body: { text: "n-${run.id}" } }, { method: GET, path: /me, identity: ana }]'
same='[{ body: { text: "n-${run.id}" } }, { headers: { X-Try: again }, body: { text: "n-${run.id}" } }]'
model='    model:
      states: [empty, noted]
      start: empty
      moves: { write: { empty: noted, noted: noted } }
      reads: { read: { fact: $.body.state } }'
campaign without-model "$two" 200 ''
campaign two-requests "$two" 200 "$model"
campaign with-bodies "$same" 201 "$model"
sed -i.bak 's/copies: .* }, expect: { equal: { "$.answers\[0/copies: 2, body: { text: "n-${run.id}" } }, expect: { equal: { "$.answers[0/' proctor/specs/a.yaml
rm proctor/specs/a.yaml.bak
commit same
say same-request 'DSC-[0-9]+|RESULT: [A-Z ]*[A-Z]' proctor validate
say same-request 'RESULT: [A-Z ]*[A-Z]' proctor discover
