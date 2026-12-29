#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
cd "$tmp" || exit 9

each() {
	label=$1
	shift
	for _ in $(seq 40); do "$@"; done | sort -u | sed "s/^/$label: /"
}

answer() {
	printf 'version: 1\nroutes:\n  - { id: ai, match: { method: POST, path: /v1/messages }, respond: { anthropic: { %s } } }\n' "$1" >"$tmp/routes.yaml"
	proctor-sim http --addr 127.0.0.1:0 --file "$tmp/routes.yaml" 2>&1 | sed "s#$tmp/##"
}
each compaction answer 'content: [{ compaction: { content: a, encrypted_content: 1, signature: 2 } }]'
each usage answer 'text: a, usage: { cache_creation_input_tokens: a, cache_read_input_tokens: b }'

proctor-sim ses --addr 127.0.0.1:0 >"$tmp/ses.log" 2>&1 &
sim=$!
trap 'kill $sim; rm -rf "$tmp"' EXIT
tries=0
until port=$(sed -n 's/.*127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$tmp/ses.log" | head -n 1) && [ -n "$port" ]; do
	tries=$((tries + 1))
	[ "$tries" -le 100 ] || { cat "$tmp/ses.log"; exit 9; }
	sleep 0.1
done
mail() {
	curl -sS -X POST -H 'Content-Type: application/json' -d '{"FromEmailAddress":"a@example.com","Destination":{"ToAddresses":["b@example.com"]},"Content":{"Simple":{"Subject":{"Data":"s"},"Body":{"Text":{},"Html":{}}}}}' "http://127.0.0.1:$port/v2/email/outbound-emails"
}
each mail mail

publish() {
	"$driver" <<Y 2>&1 | sed -n 's/.*"id":3,.*"message":"\(.*\)","data".*/\1/p'
{"jsonrpc":"2.0","id":1,"method":"hello","params":{"protocol":$protocol,"core_version":"0"}}
{"jsonrpc":"2.0","id":2,"method":"configure","params":{"policy":{"publish_queues":["q"]},"connection":{},"secrets":{"url":"amqp://nobody:nothing@127.0.0.1:1/%2F"}}}
{"jsonrpc":"2.0","id":3,"method":"call","params":{"op":"publish","args":{"routing_key":"q","body":"b","properties":{"content_type":"a\\u0001","correlation_id":"a\\u0001","type":"a\\u0001"}},"credential":null,"deadline_ms":5000}}
Y
}
driver=$(dirname "$(command -v proctor)")/proctor-driver-rabbitmq
protocol=$(echo '{"jsonrpc":"2.0","id":1,"method":"hello","params":{"protocol":0,"core_version":"0"}}' | "$driver" | sed 's/.*this driver speaks protocol \([0-9]*\).*/\1/')
each publish publish
