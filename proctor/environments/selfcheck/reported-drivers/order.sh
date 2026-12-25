#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/lib.sh

script=$PWD/proctor/environments/selfcheck/reported-drivers/order.py
cat >"$tmp/r.yaml" <<'Y'
version: 1
routes:
  - { id: r, match: { method: GET, path: /r }, respond: { json: { ok: true } } }
Y
"$bin/proctor-sim" http --file "$tmp/r.yaml" --addr 127.0.0.1:0 >"$tmp/sim.log" 2>&1 &
sim=$!
n=0
until grep -q ' version ' "$tmp/sim.log"; do
	n=$((n + 1))
	[ "$n" -lt 100 ] || { cat "$tmp/sim.log"; exit 1; }
	sleep 0.1
done
port=$(sed -n 's#.*http[: ][/]*127\.0\.0\.1:\([0-9][0-9]*\).*#\1#p' "$tmp/sim.log" | head -n 1)
python3 -I "$script" "http://127.0.0.1:$port" 40
kill "$sim"
