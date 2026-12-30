#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

suite() {
	repo "$1"
	prepare=yes config
	passing
	printf '#!/bin/sh\n: >"%s/preparing-%s"\nsleep %s\nexit %s\n' "$tmp" "$1" "$2" "${5:-0}" >proctor/env/prepare.sh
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

mkdir "$tmp/slow"
printf '#!/bin/sh\nsleep 0.1\nexec %s "$@"\n' "$(command -v git)" >"$tmp/slow/git"
chmod +x "$tmp/slow/git"
suite prepare 9 2 0 && PATH=$tmp/slow:$PATH start prepare '' prepare &
suite brief 11 0 0 && start brief --brief brief &
suite json 1 11 0 && start json --json json &
suite balanced 6 5 12s && start balanced --brief balanced &
suite broken 11 0 0 1 && start broken '' broken &
suite quick 3 0 0 && start quick --brief quick &
suite shared 3 0 0 && {
	start shared '' shared &
	until_there "$tmp/preparing-shared"
	start shared '' second &
	TMPDIR=$tmp/t-shared proctor run --no-progress --json >"$tmp/stopped.out" 2>"$tmp/stopped.err" &
	stopped=$!
	until grep -q 'waiting for another run' "$tmp/stopped.err" || ! kill -0 "$stopped"; do sleep 0.1; done
	sleep 0.2
	kill "$stopped"
	wait "$stopped"
	echo $? >"$tmp/stopped.code"
	wait
} &
suite kept 1 1 0 && TMPDIR=$tmp/t-kept proctor env up >"$tmp/up.out" 2>&1 && start kept '--reuse-instance 1' kept && TMPDIR=$tmp/t-kept proctor env down >"$tmp/down.out" 2>&1 &
wait
for name in prepare brief json balanced broken quick shared second kept; do
	echo "$name: exit $(cat "$tmp/$name.code")"
	grep -A1 "^Time:" "$tmp/$name.out" | if [ "$name" = prepare ]; then
		sed -E 's/^Time: [0-9.]+m?s checking/Time: PART checking/'
	else
		sed -E 's/^Time: [0-9.]+m?s checking the suite, /Time: /'
	fi | sed 's/^/  /'
	sed 's/^/  /' "$tmp/$name.err"
done | sed -E 's/, [0-9]+ms starting//; s/[0-9]+ms/SHORT/g; s/ [0-9](\.[0-9])?s/ SECONDS/g; s/ [0-9]{2}s/ TIME/g; /log of this run/d'
echo "stopped: exit $(cat "$tmp/stopped.code")"
python3 - "$tmp/json.out" "$tmp/stopped.out" <<'P'
import json, sys
t = json.load(open(sys.argv[1]))["instances"]["timing"]
s = json.load(open(sys.argv[2]))["instances"]["timing"]
print("stopped while it waited:", {k: v >= 200 for k, v in s.items() if k != "checking_ms"})
print("report:", {k: v >= 1000 for k, v in t.items() if k != "checking_ms"}, "checking measured:", t["checking_ms"] > 0)
P
