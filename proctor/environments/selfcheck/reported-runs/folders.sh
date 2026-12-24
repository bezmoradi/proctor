#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

held='while [ -e '$tmp/hold' ]; do sleep 0.1; done'
for name in old busy kept leftup recent unknown broken last; do
	repo "$name"
	config
	passing
	if [ "$name" = busy ]; then
		printf '#!/bin/sh\n: >"%s"\n%s\n' "$tmp/busy-down" "$held" >proctor/env/down.sh
	fi
	if [ "$name" = leftup ]; then
		printf '#!/bin/sh\n: >"%s"\nexec sleep 60\n' "$tmp/leftup-up" >proctor/env/up.sh
	fi
	commit base
done
checkouts=$TMPDIR/proctor-instances/reported-runs/checkouts

used() {
	cd "$tmp/$1" || exit 9
	shift
	"$@" >"$tmp/said" 2>&1 || cat "$tmp/said"
}
folder() {
	grep -lx "$tmp/$1" "$checkouts"/*/checkout | sed 's,/checkout$,,'
}
days_ago() {
	python3 -c 'import datetime, sys; print((datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=int(sys.argv[1]))).strftime("%Y-%m-%dT%H:%M:%SZ"))' "$1"
}
listed() {
	echo "$1: $(cat "$checkouts"/*/checkout | sed 's,.*/,,' | sort | paste -sd ' ' -)"
}

for name in old recent unknown broken; do used "$name" proctor run --no-progress; done
used kept proctor env up
: >"$tmp/hold"
(cd "$tmp/busy" && exec proctor run --no-progress >"$tmp/busy-said" 2>&1) &
busy=$!
until_there "$tmp/busy-down"
(cd "$tmp/leftup" && exec proctor run --no-progress >/dev/null 2>&1) &
leftup=$!
until_there "$tmp/leftup-up"
kill -9 "$leftup"
wait "$leftup" 2>/dev/null
listed 'before'
for name in old busy kept leftup; do days_ago 15 >"$(folder "$name")/last-used"; done
days_ago 13 >"$(folder recent)/last-used"
rm -f "$(folder unknown)/last-used"
echo soon >"$(folder broken)/last-used"
unknown=$(folder unknown)/last-used
mkdir "$checkouts/mine" "$checkouts/0123456789abcdef"
echo "$tmp/old" >"$checkouts/0123456789abcdef/checkout"
days_ago 99 >"$checkouts/0123456789abcdef/last-used"
cd "$tmp/last" || exit 9
lines=3 say 'the run' 'parsing time "soon"|RESULT: [A-Z]+' proctor run --no-progress --instances 1
[ -d "$checkouts/mine" ] && [ -d "$checkouts/0123456789abcdef" ] && echo "folders proctor didn't make stay"
rm -r "$checkouts/mine" "$checkouts/0123456789abcdef"
listed 'after'
if [ "$(cut -c1-10 "$unknown")" = "$(days_ago 0 | cut -c1-10)" ]; then
	echo 'the unknown one counts from now'
fi
rm "$tmp/hold"
wait "$busy"
used kept proctor env down
