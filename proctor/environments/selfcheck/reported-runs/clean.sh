#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

for name in old gone kept recent left here; do
	repo "$name"
	config
	passing
	printf '#!/bin/sh\nhead -c 3145728 /dev/zero >"$PROCTOR_SHARED_DIR/cache"\n' >proctor/env/prepare.sh
	chmod +x proctor/env/prepare.sh
	sed 's/environment: {/environment: { prepare: env\/prepare.sh,/' proctor/proctor.yaml >"$tmp/with-prepare"
	cp "$tmp/with-prepare" proctor/proctor.yaml
	commit base
done
checkouts=$TMPDIR/proctor-instances/reported-runs/checkouts

folder() {
	grep -lx "$tmp/$1" "$checkouts"/*/checkout | sed 's,/checkout$,,'
}
days_ago() {
	python3 -c 'import datetime, sys; print((datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=int(sys.argv[1]))).strftime("%Y-%m-%dT%H:%M:%SZ"))' "$1"
}
shown() {
	label=$1
	shift
	"$@" >"$tmp/said" 2>&1
	code=$?
	echo "--- $label: exit $code"
	sed -E -e "s#$tmp#TMP#g" -e 's/[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z/WHEN/' -e 's#checkouts/[0-9a-f]{16}#checkouts/KEY#' -e 's#removing-[0-9a-f]{16}#removing-KEY#' "$tmp/said" | grep -v '^Instance: ' | sort
}

for name in old gone recent here; do (cd "$tmp/$name" && proctor run --no-progress >/dev/null 2>&1) || exit 9; done
(cd "$tmp/kept" && proctor env up >/dev/null 2>&1) || exit 9
for name in old gone kept; do days_ago 4 >"$(folder "$name")/last-used"; done
(cd "$tmp/left" && printf '#!/bin/sh\nkill -9 "$PPID"\nsleep 1\n' >proctor/env/up.sh && proctor run --no-progress) >/dev/null 2>&1
mkdir "$checkouts/mine" "$checkouts/removing-0123456789abcdef"
mkdir "$(folder old)/shared/closed"
chmod 000 "$(folder old)/shared/closed"
mv "$tmp/gone" "$tmp/moved"
mv "$tmp/left" "$tmp/moved-left"
shown status proctor env status
shown 'clean for 120h' proctor env clean --unused-for 120h
shown clean proctor env clean
shown 'clean again' proctor env clean
shown 'no time' proctor env clean --unused-for 0s
days_ago 1 >"$(folder recent)/last-used"
shown 'clean now' proctor env clean --unused-for 1h
echo "--- json"
proctor env clean --json | tr -d ' \n'
echo
(cd "$tmp/kept" && proctor env down >/dev/null 2>&1)
ls "$checkouts" | sed 's/^[0-9a-f]\{16\}$/KEY/'
