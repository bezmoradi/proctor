#!/bin/sh
. proctor/environments/selfcheck/sim-guards/orders.sh
loosened() {
	edited "$1"
	change orders.yaml "$2"
	shown
}
loosened body-field-gone 's/amount: 5, //'
loosened body-list-shorter 's/\[a, b\]/[a]/'
loosened body-number-as-text 's/amount: 5/amount: "5"/'
loosened body-object-became-text 's/params: { amount.*\] }/params: any/'
loosened body-field-added 's/amount: 5/amount: 5, currency: EUR/'
loosened path-pattern-looser "s/matches: '\[^@\]+/matches: '.*/"
loosened path-pattern-became-text-it-matches "s/{ matches: '\[^@\]+.*test' }/a@example.test/"
loosened path-pattern-became-text-it-refuses "s/{ matches: '\[^@\]+.*test' }/a@example.com/"
loosened path-pattern-became-number "s/{ matches: '\[^@\]+.*test' }/7/"
loosened path-contains-less 's/contains: rush/contains: r/'
loosened path-text-became-pattern "s/SKU-1/{ matches: 'SKU-.' }/"
loosened path-gone 's/, "$.paid": true//'
loosened path-of-another-item 's/items\[\*\]/items[0]/'
loosened path-added 's/"$.paid": true/"$.paid": true, "$.vip": true/'
loosened tools-exactly-became-include 's/tools_exactly/tools_include/'
loosened tools-exactly-fewer 's/\[search, add\]/[search]/'
loosened tools-in-another-order 's/\[search, add\]/[add, search]/'
loosened prompt-looser "s/'(?s)\.\*refund\.\*'/'(?s).*'/"
loosened system-and-turn-gone 's/, system_matches.*first/ /'
loosened another-turn 's/turn: first/turn: followup/'
loosened tools-include-gone 's/tools_include: \[search\], //'
loosened tools-include-became-exactly 's/tools_include: \[search\]/tools_exactly: [search, add]/'
loosened another-api 's/, openai: { tools/, openai_responses: { tools/'
loosened answer-null-became-empty 's/note: null/note: {}/'
loosened answer-another-kind 's/respond: { text: ordered }/respond: { json: { state: ordered }, delay: 1s }/'
loosened answer-gone 's/{ text: ordered }/{ status: 200 }/'
