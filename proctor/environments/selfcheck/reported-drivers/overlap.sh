#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/lib.sh
export lines=12
call='{ id: call, do: app.request, identity: anonymous, with: { method: POST, path: /a, body: { run: "${run.id}" } }, expect: { equal: { $.status: 500 } } }'
got='{ id: got, do: vendor.received, with: { after: "${mark}", where: { $.route: a, $.body.run: "${run.id}" } }, expect: { equal: { $.count: 1 } } }'
on='expect: { equal: { $.active: true } }'

pair() {
	vendor "$1" "$4" a "${5:-}"
	last=${5:-a}
	echo 'scenarios:' >proctor/specs/a.yaml
	scenario S-1 "$1" <<Y
- { id: first, do: vendor.$2, as: first, $on, save: { mark: \$.last_seq } }
- $call
- $got
- { id: second, do: vendor.$3, as: second, $on, save: { later: \$.last_seq } }
- { id: again, do: app.request, identity: anonymous, with: { method: POST, path: /$last, body: { again: "\${run.id}" } }, expect: { equal: { \$.status: 500 } } }
- { id: seen, do: vendor.received, with: { after: "\${later}", where: { \$.route: $last, \$.body.again: "\${run.id}" } }, expect: { equal: { \$.count: 1 } } }
Y
	commit base
}

refusal='FAKE-03|step second|overlaps the [a-z]+ on (route [a-z]|every route) that step [a-z]+ set|RESULT: [A-Z]+'
pair same 'fail, with: { route: a, status: 500 }' 'fail, with: { route: a, status: 500 }' ''
say same "$refusal" proctor validate
pair every 'fail, with: { route: "*", status: 500 }' 'respond, with: { route: a, answers: [{ status: 500 }] }' ''
say every "$refusal" proctor validate
pair used-up 'fail, with: { route: a, status: 500, times: 1 }' 'fail, with: { route: a, status: 500 }' ''
say used-up "$refusal" proctor run --no-progress
pair other-route 'fail, with: { route: a, status: 500 }' 'fail, with: { route: b, status: 500 }' '' b
say other-route "$refusal" proctor validate
pair not-used-up 'fail, with: { route: a, status: 500, times: 2 }' 'fail, with: { route: a, status: 500 }' ''
say own-at-run 'FAKE-03: the fault on route a would overlap the active fault|which an earlier step of this scenario set|give each a scenario of its own|an earlier scenario or run left it behind|RESULT: [A-Z]+' proctor run --no-progress

vendor left '' a ''
cat >proctor/env/left.sh <<'S'
curl -sf -X POST "$1/__proctor/faults" -H 'Content-Type: application/json' -d '{"route":"a","status":500,"ttl_ms":600000}' >/dev/null
S
echo 'sh proctor/env/left.sh "http://127.0.0.1:$p" || exit 1' >>proctor/env/up.sh
echo 'scenarios:' >proctor/specs/a.yaml
scenario S-1 left <<Y
- { id: first, do: vendor.fail, as: first, with: { route: a, status: 500 }, $on, save: { mark: \$.last_seq } }
- $call
- $got
Y
commit base
say left-at-run 'FAKE-03: the fault on route a would overlap the active fault|which an earlier step of this scenario set|an earlier scenario or run left it behind|is deleted with DELETE /__proctor/faults/|RESULT: [A-Z]+' proctor run --no-progress

pair campaign 'fail, with: { route: a, status: 500, times: 1 }' 'fail, with: { route: a, status: 500 }' 'discovery: discovery.yaml'
cat >proctor/discovery.yaml <<'Y'
version: 1
faults:
  - { id: a-down, driver: vendor, fail: { route: "*", status: 503 }, scenarios: [S-1], expect: pass }
Y
commit campaign
say campaign 'DSC-06|its fail on every route overlaps the fail on route a that step first of scenario S-1 sets|RESULT: [A-Z]+' proctor validate
