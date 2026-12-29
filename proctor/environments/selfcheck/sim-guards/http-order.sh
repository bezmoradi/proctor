#!/bin/sh
. proctor/environments/selfcheck/sim-guards/orders.sh
before() {
	edited "$1"
	insert orders.yaml 'id: refund' <<Y
  - id: early
    match: { method: POST, path: $2 }
    respond: { status: 500 }
Y
	shown
}
before body-that-rules-it-out '/rpc, body: { method: cancel }'
before inner-body-that-rules-it-out '/rpc, body: { method: refund, params: { amount: 6 } }'
before object-that-rules-it-out '/rpc, body: { method: { name: refund } }'
before body-of-other-fields '/rpc, body: { id: 1 }'
before same-number-with-fraction '/rpc, body: { params: { amount: 5.0 } }'
before body-paths '/rpc, body_paths: { "$.method": cancel }'
before path-that-rules-it-out '/orders, body_paths: { "$.paid": false }'
before path-through-a-list '/orders, body_paths: { "$.items[*].sku": SKU-2 }'
before path-with-a-pattern '/orders, body_paths: { "$.paid": { matches: "no" } }'
before turn-that-rules-it-out '/v1/messages, anthropic: { turn: followup }'
before tools-that-rule-it-out '/v1/messages, anthropic: { tools_exactly: [search] }'
before tools-that-may-match '/v1/messages, anthropic: { tools_include: [search] }'
before another-api '/v1/messages, openai: { turn: followup }'
