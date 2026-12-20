#!/bin/sh
set -eu
i=0
while [ "$i" -lt 101 ]; do
	curl -fsS -o /dev/null -X POST -H 'Content-Type: application/json' -d "{\"run\":\"$1\"}" "$SIM_URL/upload"
	i=$((i + 1))
done
echo sent
