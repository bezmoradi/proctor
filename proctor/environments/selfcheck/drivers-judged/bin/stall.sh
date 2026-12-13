#!/bin/sh
set -u
out=$(curl -sS -N --max-time "$2" -w '\ncurl time %{time_total}\n' -H 'content-type: application/json' \
	-d "{\"model\":\"m-fixture\",\"max_tokens\":8,\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"$1\"}]}" \
	"$SIM_URL/v1/messages" 2>/dev/null)
code=$?
printf '%s\ncurl exit %s\n' "$out" "$code"
