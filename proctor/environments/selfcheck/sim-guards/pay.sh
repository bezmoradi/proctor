#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/sim-guards/lib.sh
base grpc pay.yaml '$.method: pay.v1.Payments/WatchCharge' <<'Y'
version: 1
protos: [pay.proto, money.proto]
redact: { metadata: [X-Key], fields: [card.cvc] }
routes:
  - id: declined
    match: { service: pay.v1.Payments, method: Charge, metadata: { X-Region: eu, authorization: { matches: "Bearer .+" } }, message: { amount_cents: 999, card: { brand: visa } } }
    respond: { status: { code: FAILED_PRECONDITION, message: declined } }
  - id: charged
    match: { service: pay.v1.Payments, method: Charge }
    respond: { message: { id: ch_1, total: { currency: EUR, units: 15 } }, delay: 50ms }
  - id: watch
    match: { service: pay.v1.Payments, method: WatchCharge, message: { after: 5, since: "2026-01-01T00:00:00Z", wait: 1.5s, key: a-b_, states: [1, 2], live: true, rate: 0.1 } }
    respond: { messages: [{ state: PENDING }, { state: CAPTURED }] }
Y
echo 'syntax = "proto3"; package pay.v1;' >"$folder/pay.proto"
cp "$folder/pay.proto" "$folder/money.proto"
