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
	(cd "$d" && proctor init --project "round6-$(basename "$d")" >/dev/null) || exit 9
done
printf 'protected_paths: ["k/ss.json"]\n' >>"$u/proctor/proctor.yaml" || exit 9
awk '{ print } /^    name: / && !done { print "    transcript: true"; done = 1 }' "$u/proctor/specs/health.yaml" >"$tmp/health.yaml" || exit 9
mv "$tmp/health.yaml" "$u/proctor/specs/health.yaml" || exit 9
printf '#!/bin/sh\nexit 1\n' >"$u/proctor/env/up.sh" || exit 9
for f in CODEOWNERS .gitattributes .gitmodules .lfsconfig; do
	: >"$u/$f" || exit 9
done
for d in "$u" "$r"; do
	git -C "$d" add -A && git -C "$d" commit -qm one || exit 9
done
(cd "$u" && proctor validate >/dev/null 2>&1) || exit 9
docs=$(printf '\346\226\207\346\241\243')
report=$(printf '\346\212\245\345\221\212')
lambda=$(printf '\316\273.md')
ss=$(printf '\303\237.json')

written() {
	if [ -e "$1" ]; then echo yes; else echo no; fi
}

counted() {
	grep -c "$1" "$tmp/stderr"
}

cd "$u" || exit 9
case $1 in
unicode)
	mkdir "$docs" "$r/$docs" k || exit 9
	for name in "$docs/r.json" "$report" "$lambda" "k/$ss"; do
		proctor run --no-progress --only nosuch --report "$name" >/dev/null 2>"$tmp/stderr"
		code=$?
		echo "$name: exit $code written $(written "$name"): $(counted 'is inside the protected paths')"
	done
	proctor run --no-progress --received "$r/$docs/out" >"$tmp/stderr" 2>&1
	code=$?
	echo "received $docs/out: exit $code written $(written "$r/$docs/out"): $(counted 'is inside the protected paths')"
	;;
nested)
	git -C "$r" init -q -b main proctor/n || exit 9
	proctor run --no-progress --only nosuch --report "$r/proctor/n/r.json" >/dev/null 2>"$tmp/stderr"
	echo "report: exit $? written $(written "$r/proctor/n/r.json"): $(counted 'is inside the protected paths of proctor/proctor.yaml in the repository ')"
	proctor run --no-progress --received "$r/proctor/n/rcv" >"$tmp/stderr" 2>&1
	echo "received: exit $? written $(written "$r/proctor/n/rcv"): $(counted 'is inside the protected paths of proctor/proctor.yaml in the repository ')"
	;;
git-dir)
	git init -q --bare "$tmp/bare.git" || exit 9
	for t in .git/r.json "$r/.git/r.json" "$tmp/bare.git/r.json" sub/.git; do
		mkdir -p sub || exit 9
		proctor run --no-progress --only nosuch --report "$t" >/dev/null 2>"$tmp/stderr"
		code=$?
		echo "$t: exit $code written $(written "$t"): $(counted ', a Git directory, where Git keeps')" | sed "s|$tmp|@TMP@|g"
	done
	for t in "$r/.git/rcv" "$tmp/bare.git/rcv"; do
		proctor run --no-progress --received "$t" >"$tmp/stderr" 2>&1
		code=$?
		echo "received $t: exit $code written $(written "$t"): $(counted ', a Git directory, where Git keeps')" | sed "s|$tmp|@TMP@|g"
	done
	;;
tmpdir)
	TMPDIR=$r/proctor proctor run --no-progress >/dev/null 2>"$tmp/stderr"
	echo "run: exit $? written $(written "$r/proctor/proctor-instances"): $(counted ': set TMPDIR to a folder outside them$')"
	TMPDIR=$r/proctor proctor validate >/dev/null 2>"$tmp/stderr"
	echo "validate: exit $?: $(counted ': set TMPDIR to a folder outside them$')"
	mkdir "$u/tmp" || exit 9
	TMPDIR=$u/tmp proctor run --no-progress >"$tmp/stderr" 2>&1
	echo "inside -r: exit $? written $(written "$u/tmp/proctor-instances"): $(counted ': set TMPDIR to a folder outside that repository$')"
	;;
*)
	echo "unknown case $1" >&2
	exit 9
	;;
esac
