#!/bin/sh
. proctor/environments/selfcheck/diff-guards/lib.sh
base <<'Y'
project: rpc
manifest: manifest.yaml
drivers:
  tools: { official: mcp, policy: { tools: { search: { kind: read } } } }
  vendor: { official: fake, policy: { mode: http, file: environments/sims/vendor.yaml } }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: the application's tools answer
    steps:
      - { id: open, do: tools.connect, with: { path: /mcp }, expect: { equal: { $.status: 200 } }, save: { session: $handle } }
      - { id: call, do: tools.call_tool, on: "${session}", with: { name: search, arguments: { q: a } }, expect: { equal: { $.is_error: false } } }
Y
cat >proctor/environments/sims/vendor.yaml <<'Y'
version: 1
routes:
  - { id: pay, match: { method: POST, path: /pay }, respond: { status: 201 } }
Y
route() {
	edited "$1"
	change environments/sims/vendor.yaml "\$s#\$#\\
  - { id: added, match: { method: $2, path: /rpc$3 }, respond: { status: 200 } }#"
	shown
}
route the-tool-a-step-calls POST ', body: { method: tools/call, params: { name: search } }'
route any-tool POST ', body: { method: tools/call }'
route another-tool POST ', body: { method: tools/call, params: { name: remove } }'
route the-first-request POST ', body: { method: initialize }'
route another-method-of-the-protocol POST ', body: { method: ping }'
route not-posted PUT ', body: { method: initialize }'
route a-body-without-a-method POST ', body: { name: search }'
