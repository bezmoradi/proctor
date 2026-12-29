#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

suite() {
	repo "$1"
	prepare=yes config
	passing
	printf '#!/bin/sh\nsleep %s\nexit %s\n' "$2" "${5:-0}" >proctor/env/prepare.sh
	sed -i.bak "2i\\
sleep $3
" proctor/env/up.sh && rm proctor/env/up.sh.bak
	[ "$4" = 0 ] || sed -i.bak "s/{ id: s, /{ id: s, wait: $4, /" proctor/specs/a.yaml
	rm -f proctor/specs/a.yaml.bak
	chmod +x proctor/env/*.sh
	commit base
	name=$1
	shift 4
	[ $# = 0 ] || shift
	mkdir "$tmp/t-$name"
}
start() { TMPDIR=$tmp/t-$1 proctor run --no-progress $2 >"$tmp/$3.out" 2>"$tmp/$3.err"; echo $? >"$tmp/$3.code"; }

suite prepare 19 2 0 && start prepare '' prepare &
suite brief 21 0 0 && start brief --brief brief &
suite json 1 21 0 && start json --json json &
suite balanced 12 8 25s && start balanced '' balanced &
suite broken 21 0 0 1 && start broken '' broken &
suite quick 3 0 0 && { start quick '' quick & sleep 1; start quick '' second; wait; } &
wait
for name in prepare brief json balanced broken quick second; do
	echo "$name: exit $(cat "$tmp/$name.code")"
	grep -A1 "^Time:" "$tmp/$name.out" | sed "s/^/  /"
	sed 's/^/  /' "$tmp/$name.err"
done | sed -E 's/, [0-9]+ms starting//; s/[0-9]+ms/SHORT/g; s/ [0-9](\.[0-9])?s/ SECONDS/g; s/ [0-9]{2}s/ TIME/g; /log of this run/d'
python3 - "$tmp/json.out" <<'P'
import json, sys
t = json.load(open(sys.argv[1]))["instances"]["timing"]
print("report:", {k: v >= 1000 for k, v in t.items()})
P
