#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

repo waiting
prepare=yes config
passing
cat >proctor/env/prepare.sh <<S
#!/bin/sh
: >"$tmp/preparing"
while [ -e "$tmp/hold" ]; do sleep 0.1; done
S
chmod +x proctor/env/prepare.sh
commit base

notices() {
	echo "$1: exit $2: $(grep -c 'waiting for another run' "$3") of the notice, $(grep -c 'the wait is over, after [0-9]' "$3") of its end"
	grep -o 'proctor [a-z ]*: waiting for another run.*' "$3" | head -n 1
}

waits() {
	label=$1
	shift
	rm -f "$tmp/preparing"
	: >"$tmp/second"
	: >"$tmp/hold"
	proctor run --no-progress >"$tmp/first" 2>&1 &
	first=$!
	until_there "$tmp/preparing"
	"$@" >/dev/null 2>>"$tmp/second" &
	second=$!
	n=0
	until grep -q 'waiting for another run' "$tmp/second" || [ "$n" -gt 30 ]; do
		n=$((n + 1))
		sleep 0.1
	done
	rm "$tmp/hold"
	wait "$first" || cat "$tmp/first"
	wait "$second"
	notices "$label" "$?" "$tmp/second"
}

proctor run --no-progress >"$tmp/alone" 2>&1
notices alone "$?" "$tmp/alone"
waits run proctor run --no-progress
waits brief proctor run --brief
waits up proctor env up
proctor env down --instance 2 >/dev/null 2>&1
