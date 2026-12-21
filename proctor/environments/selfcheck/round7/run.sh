#!/bin/sh
set -u
export GIT_AUTHOR_NAME=selfcheck GIT_AUTHOR_EMAIL=selfcheck@example.invalid GIT_COMMITTER_NAME=selfcheck GIT_COMMITTER_EMAIL=selfcheck@example.invalid
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
tmp=$(mktemp -d) || exit 9
tmp=$(cd "$tmp" && pwd -P) || exit 9
trap 'rm -rf "$tmp"' EXIT
u=$tmp/u
r=$tmp/r
for d in "$u" "$r"; do
	mkdir "$d" || exit 9
	git -C "$d" init -q -b main || exit 9
	(cd "$d" && proctor init --project "round7-$(basename "$d")" >/dev/null) || exit 9
done
printf 'protected_paths: ["ss.json", "file.json"]\n' >>"$u/proctor/proctor.yaml" || exit 9
awk '{ print } /^    name: / && !done { print "    transcript: true"; done = 1 }' "$u/proctor/specs/health.yaml" >"$tmp/health.yaml" || exit 9
mv "$tmp/health.yaml" "$u/proctor/specs/health.yaml" || exit 9
printf '#!/bin/sh\nexit 1\n' >"$u/proctor/env/up.sh" || exit 9
for d in "$u" "$r"; do
	git -C "$d" add -A && git -C "$d" commit -qm one || exit 9
done
(cd "$u" && proctor validate >/dev/null 2>&1) || exit 9
docs=$(printf '\346\226\207\346\241\243')
report=$(printf '\346\212\245\345\221\212')
lambda=$(printf '\316\273.json')
acute=$(printf 's\305\233.json')
sharp=$(printf '\303\237.json')
longs=$(printf '\305\277s.json')
fi=$(printf '\357\254\201le.json')
joined=$(printf '.git\342\200\214modules')
gitdir=$(printf '.g\342\200\214it')

written() {
	if [ -e "$1" ]; then echo yes; else echo no; fi
}

counted() {
	grep -c "$1" "$tmp/stderr"
}

cd "$u" || exit 9
case $1 in
beyond-ascii)
	for name in "$report/r.json" "$report.json" "$lambda" "$acute"; do
		proctor run --no-progress --only nosuch --report "$name" >/dev/null 2>"$tmp/stderr"
		code=$?
		echo "$name: exit $code written $(written "$name"): $(counted 'is inside the protected paths') $(counted "folder .* doesn't exist")"
	done
	proctor run --no-progress --received "$r/$docs" >"$tmp/stderr" 2>&1
	code=$?
	echo "received $docs: exit $code written $(written "$r/$docs"): $(counted 'is inside the protected paths')"
	;;
ignored)
	proctor run --no-progress --only nosuch --report "$joined" >/dev/null 2>"$tmp/stderr"
	code=$?
	echo "report: exit $code written $(written "$joined"): $(counted 'is inside the protected paths')"
	proctor run --no-progress --received "$tmp/$gitdir" >"$tmp/stderr" 2>&1
	code=$?
	echo "received: exit $code written $(written "$tmp/$gitdir"): $(counted 'a Git directory')"
	;;
folds)
	for name in "$sharp" "$longs" "$fi"; do
		proctor run --no-progress --only nosuch --report "$name" >/dev/null 2>"$tmp/stderr"
		code=$?
		echo "$name: exit $code written $(written "$name"): $(counted 'is inside the protected paths')"
	done
	;;
*)
	echo "unknown case $1" >&2
	exit 9
	;;
esac
