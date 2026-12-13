#!/bin/sh
set -eu
sum() {
	if command -v sha256sum >/dev/null 2>&1; then
		printf '%s' "$1" | sha256sum | cut -d' ' -f1
	else
		printf '%s' "$1" | shasum -a 256 | cut -d' ' -f1
	fi
}
first="{ \"role\": \"user\",  \"content\": \"kept-$1\" }"
second='{"role":"assistant","content":[ {"type":"text","text":"Kept."} ]}'
third="{\"role\":\"user\",\"content\":\"kept-$1 again\"}"
body="{\"model\" : \"m-fixture\", \"max_tokens\": 8,
 \"messages\": [ $first, $second,$third ] }"
status=$(printf '%s' "$body" | curl -sS -o /dev/null -w '%{http_code}' -H 'content-type: application/json' --data-binary @- "$SIM_URL/v1/messages")
printf '{"status":%s,"whole":"%s","model":"%s","messages":["%s","%s","%s"]}\n' "$status" "$(sum "$body")" "$(sum '"m-fixture"')" "$(sum "$first")" "$(sum "$second")" "$(sum "$third")"
