#!/bin/sh
set -u
export GIT_AUTHOR_NAME=selfcheck GIT_AUTHOR_EMAIL=selfcheck@example.invalid GIT_COMMITTER_NAME=selfcheck GIT_COMMITTER_EMAIL=selfcheck@example.invalid
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
src=$(pwd)
tmp=$(mktemp -d) || exit 9
tmp=$(cd "$tmp" && pwd -P) || exit 9
trap 'rm -rf "$tmp"' EXIT
r=$tmp/repo
mkdir "$r" || exit 9
cd "$r" || exit 9
git init -q -b main || exit 9
proctor init --project "round3b-$1" >/dev/null || exit 9

case $1 in
report-folder-untouched)
	mkdir out || exit 9
	touch -t 202001010000 out "$tmp/marker" || exit 9
	proctor run -c nope/proctor.yaml --report out/r.json >/dev/null 2>"$tmp/stderr"
	echo "exit $?"
	sed -n 's/^proctor run: \(no report written to out\/r.json\): .*/\1/p' "$tmp/stderr"
	echo "changed: [$(find out -maxdepth 0 -newer "$tmp/marker")]"
	echo "entries: [$(ls -A out)]"
	;;
config-case)
	mkdir sub || exit 9
	cp -R proctor sub/ || exit 9
	git add -A && git commit -qm one || exit 9
	proctor run -c PROCTOR/proctor.yaml --no-progress --only nosuch --report proctor/c1.json >/dev/null 2>&1
	echo "-c PROCTOR: exit $? written: $(ls proctor/c1.json 2>/dev/null)"
	proctor run -c PROCTOR/proctor.yaml --authoritative --instances 0 --report proctor/c2.json >/dev/null 2>&1
	echo "authoritative -c PROCTOR: exit $? written: $(ls proctor/c2.json 2>/dev/null)"
	proctor run -r SUB --no-progress --only nosuch --report sub/proctor/c3.json >/dev/null 2>&1
	echo "-r SUB: exit $? written: $(ls sub/proctor/c3.json 2>/dev/null)"
	proctor run -r sub --no-progress --only nosuch --report sub/proctor/c4.json >/dev/null 2>&1
	echo "-r sub: exit $? written: $(ls sub/proctor/c4.json 2>/dev/null)"
	;;
unicode-form)
	nfc=$(printf 'caf\303\251.json')
	nfd=$(printf 'cafe\314\201.json')
	printf 'protected_paths: ["%s", "%s"]\n' "$nfc" "x$nfd" >>proctor/proctor.yaml || exit 9
	git add -A && git commit -qm one || exit 9
	proctor validate >/dev/null 2>&1 || exit 9
	for name in "$nfc" "$nfd" "x$nfc" "x$nfd"; do
		proctor run --no-progress --only nosuch --report "$name" >/dev/null 2>"$tmp/stderr"
		code=$?
		if [ -e "$name" ]; then w=yes; else w=no; fi
		echo "exit $code written $w: $(grep -c 'is inside the protected paths' "$tmp/stderr")"
		rm -f "$name"
	done
	;;
other-repo)
	git add -A && git commit -qm one || exit 9
	u=$tmp/u
	mkdir "$u" || exit 9
	git -C "$u" init -q -b main || exit 9
	cd "$u" || exit 9
	proctor run --report "$r/proctor/z1.json" --bogus -r "$r" >/dev/null 2>"$tmp/stderr"
	echo "-r dropped: exit $? written: $(ls "$r/proctor/z1.json" 2>/dev/null | sed "s|$tmp|@TMP@|")"
	proctor run -r "$u" --only nosuch --report "$r/proctor/z2.json" >/dev/null 2>&1
	echo "-r another repository: exit $? written: $(ls "$r/proctor/z2.json" 2>/dev/null | sed "s|$tmp|@TMP@|")"
	proctor run -r "$u" --only nosuch --report "$r/z3.json" >/dev/null 2>&1
	echo "outside its protected paths: exit $? written: $(ls "$r/z3.json" 2>/dev/null | sed "s|$tmp|@TMP@|")"
	;;
trailing-slash)
	git add -A && git commit -qm one || exit 9
	mkdir "$tmp/out" || exit 9
	proctor run --no-progress --only nosuch --report "$tmp/out/r.json/" >/dev/null 2>"$tmp/stderr"
	echo "exit $?"
	sed "s|$tmp|@TMP@|g" "$tmp/stderr"
	echo "entries: [$(ls -A "$tmp/out")]"
	;;
link-dotdot-outside-git)
	c=$tmp/cwd
	mkdir "$c" "$tmp/plain" "$tmp/plain/sub" || exit 9
	cp -R proctor "$c/" || exit 9
	cp -R proctor "$tmp/plain/" || exit 9
	printf 'broken: [\n' >>"$tmp/plain/proctor/proctor.yaml" || exit 9
	ln -s "$tmp/plain/sub" "$c/link" || exit 9
	cd "$c" || exit 9
	proctor validate -r link/.. >"$tmp/stdout" 2>&1
	echo "outside Git: exit $? INT-15: $(grep -c 'INT-15' "$tmp/stdout")"
	git init -q -b main || exit 9
	proctor validate -r link/.. >"$tmp/stdout" 2>&1
	echo "from a repository: exit $? INT-15: $(grep -c 'INT-15' "$tmp/stdout")"
	;;
help-environment)
	for c in run validate; do
		echo "$c: $(proctor "$c" --help | grep -c 'with environment')"
	done
	;;
sequence-batch-of-one)
	f=proctor/environments/selfcheck/discover-seq-progress
	mkdir -p "$(dirname "$f")" || exit 9
	cp -R "$src/$f" "$f" || exit 9
	sed 's/cases: 40/cases: 27/' "$f/discovery.yaml" >"$tmp/d.yaml" && cat "$tmp/d.yaml" >"$f/discovery.yaml" || exit 9
	git add -A && git commit -qm one || exit 9
	proctor discover --json -c "$f/proctor.yaml" 2>&1 >/dev/null | sed -n 's/^proctor discover: seed 1 sequence TICK-SEQ: \(.*\) (.*s)$/\1/p'
	;;
*)
	echo "unknown case $1" >&2
	exit 9
	;;
esac
