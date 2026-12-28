#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/sim-guards/lib.sh
base http orders.yaml '$.route: refund' <<'Y'
version: 1
routes:
  - id: refund
    match: { method: POST, path: /rpc, body: { method: refund, params: { amount: 5, tags: [a, b] } } }
    respond: { json: { state: refunded, note: null } }
  - id: order
    match: { method: POST, path: /orders, body_paths: { "$.email": { matches: '[^@]+@example\.test' }, "$.tags": { contains: rush }, "$.items[*].sku": SKU-1, "$.paid": true } }
    respond: { text: ordered }
  - id: chat
    match: { method: POST, path: /v1/messages, anthropic: { tools_exactly: [search, add], prompt_matches: '(?s).*refund.*', system_matches: be brief, turn: first } }
    respond: { anthropic: { text: hi } }
  - id: ask
    match: { method: POST, path: /v1/chat, openai: { tools_include: [search], first_prompt_matches: hello } }
    respond: { openai: { text: hi } }
Y
