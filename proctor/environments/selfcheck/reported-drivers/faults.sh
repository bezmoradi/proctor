#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/lib.sh
vendor fired 'discovery: discovery.yaml' a b
echo 'scenarios:' >proctor/specs/a.yaml
sent='expect: { equal: { $.count: 1 } }'
scenario OWN-ANSWERS 'answers of its own on another route' <<Y
- { id: own, do: vendor.respond, as: own, with: { route: b, answers: [{ status: 503, json: { ok: no } }] }, expect: { equal: { \$.active: true } }, save: { mark: \$.last_seq } }
- { id: call, do: app.request, identity: anonymous, with: { method: POST, path: /b, body: { run: "\${run.id}" } }, expect: { equal: { \$.status: 503 } } }
- { id: got, do: vendor.received, with: { after: "\${mark}", where: { \$.route: b, \$.body.run: "\${run.id}" } }, $sent }
Y
scenario OWN-FAULT 'a fault of its own on another route' <<Y
- { id: own, do: vendor.fail, as: own, with: { route: b, status: 503 }, expect: { equal: { \$.active: true } }, save: { mark: \$.last_seq } }
- { id: call, do: app.request, identity: anonymous, with: { method: POST, path: /b, body: { run: "\${run.id}" } }, expect: { equal: { \$.status: 503 } } }
- { id: got, do: vendor.received, with: { after: "\${mark}", where: { \$.route: b, \$.body.run: "\${run.id}" } }, $sent }
Y
scenario BOTH 'a fault of its own on another route, and a call to the faulted one' <<Y
- { id: own, do: vendor.fail, as: own, with: { route: b, status: 503 }, expect: { equal: { \$.active: true } }, save: { mark: \$.last_seq } }
- { id: other, do: app.request, identity: anonymous, with: { method: POST, path: /b, body: { run: "\${run.id}" } }, expect: { equal: { \$.status: 503 } } }
- { id: call, do: app.request, identity: anonymous, with: { method: POST, path: /a, body: { run: "\${run.id}" } }, expect: { equal: { \$.status: 200, \$.body.ok: a } } }
- { id: got, do: vendor.received, with: { after: "\${mark}", where: { \$.route: b, \$.body.run: "\${run.id}" } }, $sent }
Y
cat >proctor/discovery.yaml <<'Y'
version: 1
faults:
  - { id: a-down, driver: vendor, fail: { route: a, status: 500 }, scenarios: [OWN-ANSWERS, OWN-FAULT, BOTH], expect: pass }
Y
commit base
proctor discover --json >"$tmp/found.json" 2>"$tmp/said"
code=$?
python3 - "$tmp/found.json" <<'P'
import json, sys
found = json.load(open(sys.argv[1]))["faults"]
for run in found["runs"]:
    print(f"{run['scenario']}: {run['status']}, fired {run.get('fired')}, {run.get('verdict')}")
P
echo "discover: exit $code"
