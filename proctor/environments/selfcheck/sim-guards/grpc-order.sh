#!/bin/sh
. proctor/environments/selfcheck/sim-guards/pay.sh
before() {
	edited "$1"
	insert pay.yaml "${3:-id: declined}" <<Y
  - id: early
    match: { service: pay.v1.Payments, method: Charge$2 }
    respond: { status: { code: UNAVAILABLE } }
Y
	shown
}
before catches-all ''
before last '' 'id: watch'
before another-text ', metadata: { X-REGION: us }' 'id: charged'
before region-that-rules-it-out ', metadata: { X-REGION: us, x-trace: a }, message: { amount_cents: 1 }'
before pattern-that-may-match ', metadata: { x-region: { matches: "e." } }, message: { currency: EUR }'
before pattern-that-cannot-match ', metadata: { x-region: { matches: "u." } }'
before both-patterns ', metadata: { authorization: { matches: "Basic .+" } }'
before another-number ', message: { amount_cents: 1000 }'
before another-number-as-text ', message: { amount_cents: "1000" }'
before same-number-as-text ', message: { amount_cents: "999" }'
before same-number-with-a-fraction ', message: { amount_cents: 999.0 }'
before enum-by-its-number ', message: { card: { brand: 1 } }'
before unset-field ', message: { card: { brand: null } }'
before another-name ', message: { amountCents: 999 }'
before inner-field-that-rules-it-out ', message: { card: { brand: amex } }'
before object-for-a-value ', message: { card: visa }'
watching() {
	edited "$1"
	insert pay.yaml 'id: watch' <<Y
  - id: early
    match: { service: pay.v1.Payments, method: WatchCharge, message: { $2 } }
    respond: { messages: [] }
Y
	shown
}
watching no-later-route-and-the-same-number-as-text 'after: "5"'
watching same-time-in-another-zone 'since: "2026-01-01T01:00:00+01:00"'
watching another-time 'since: "2026-01-01T01:00:00Z"'
watching same-duration-with-more-digits 'wait: 1.500s'
watching another-duration 'wait: 2s'
watching same-bytes-in-the-other-alphabet 'key: a+b/'
watching other-bytes 'key: a+c/'
watching same-list-with-text 'states: ["1", 2]'
watching another-list 'states: [1, 3]'
watching shorter-list 'states: [1]'
watching text-for-a-list 'states: "1"'
watching same-float-with-more-digits 'rate: 0.10000000149011612'
watching another-float 'rate: 0.1001'
watching truth-as-text 'live: "true"'
watching another-truth 'live: false'
edited moved
sed -n '/id: declined/,/respond/p' "$folder/pay.yaml" >"$tmp/route"
change pay.yaml '/id: declined/,/respond/d'
insert pay.yaml 'id: watch' <"$tmp/route"
shown
