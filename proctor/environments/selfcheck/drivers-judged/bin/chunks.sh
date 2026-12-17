#!/bin/sh
set -eu
raw=$(curl -sS --fail --raw -H 'content-type: application/json' \
	-d "{\"model\":\"m-fixture\",\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"$1\"}]}" \
	"$SIM_URL/v1/messages")
printf '%s\r\n' "$raw" | tr -d '\n' | tr '\r' '\n' | awk '
NR % 2 == 1 && $0 !~ /^[0-9a-f]+$/ { print "not a chunk size: " $0 > "/dev/stderr"; bad = 1; exit 1 }
NR % 2 == 1 {
	n = 0
	for (i = 1; i <= length($0); i++) n = n * 16 + index("0123456789abcdef", substr($0, i, 1)) - 1
	if (n == 0) exit
	writes++
	if (n > largest) largest = n
	next
}
{ body = body $0 }
END { if (bad) exit 1; printf "writes %d largest %d\n%s\n", writes, largest, body }'
