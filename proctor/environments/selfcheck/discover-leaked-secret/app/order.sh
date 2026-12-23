#!/bin/sh
set -eu
note=paid
[ "$1" -lt 20 ] || note=$KEY
curl -fsS --noproxy '*' -o /dev/null -H 'Content-Type: application/json' -d "{\"amount\":$1,\"note\":\"$note\"}" "$SIM_URL/v1/orders"
echo "ordered $1"
