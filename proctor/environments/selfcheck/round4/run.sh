#!/bin/sh
set -u
export GIT_AUTHOR_NAME=selfcheck GIT_AUTHOR_EMAIL=selfcheck@example.invalid GIT_COMMITTER_NAME=selfcheck GIT_COMMITTER_EMAIL=selfcheck@example.invalid
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
tmp=$(mktemp -d) || exit 9
tmp=$(cd "$tmp" && pwd -P) || exit 9
trap 'rm -rf "$tmp"' EXIT
r=$tmp/repo
mkdir "$r" || exit 9
cd "$r" || exit 9
git init -q -b main || exit 9
proctor init --project "round4-$1" >/dev/null || exit 9

written() {
	if [ -e "$1" ]; then echo yes; else echo no; fi
}

case $1 in
broken-repository)
	git add -A && git commit -qm one || exit 9
	u=$tmp/u
	mkdir "$u" || exit 9
	git -C "$u" init -q -b main || exit 9
	printf '[core\n' >>.git/config || exit 9
	proctor run --no-progress --only nosuch --report proctor/z1.json >/dev/null 2>"$tmp/stderr"
	echo "-r in it: exit $? written $(written proctor/z1.json): $(grep -c "^proctor run: no report written to proctor/z1.json: .*(-r \.: " "$tmp/stderr")"
	proctor run --no-progress --only nosuch --report z2.json >/dev/null 2>"$tmp/stderr"
	echo "-r in it, outside its protected folder: exit $? written $(written z2.json): $(grep -c '^proctor run: no report written to z2.json: ' "$tmp/stderr")"
	proctor run --no-progress --only nosuch --report "$tmp/z3.json" >/dev/null 2>&1
	echo "-r in it, outside it: exit $? written $(written "$tmp/z3.json")"
	cd "$u" || exit 9
	proctor run --no-progress --only nosuch --report "$r/proctor/z4.json" >/dev/null 2>"$tmp/stderr"
	echo "another -r: exit $? written $(written "$r/proctor/z4.json"): $(grep -c "(Git can't open the repository that holds it: " "$tmp/stderr")"
	;;
hard-link)
	echo '* @o' >CODEOWNERS || exit 9
	ln CODEOWNERS A || exit 9
	git add proctor CODEOWNERS && git commit -qm one || exit 9
	proctor run --no-progress --only nosuch --report codeowners >/dev/null 2>&1
	echo "codeowners: exit $? CODEOWNERS changed: [$(git status --porcelain CODEOWNERS)]"
	proctor run --no-progress --only nosuch --report A >/dev/null 2>&1
	echo "A: exit $? CODEOWNERS changed: [$(git status --porcelain CODEOWNERS)] A written: $(cmp -s A CODEOWNERS && echo no || echo yes)"
	;;
dot-parts)
	git add -A && git commit -qm one || exit 9
	o=$tmp/out
	mkdir "$o" || exit 9
	echo kept >"$o/f" || exit 9
	for p in "$o/r.json/." "$o/r.json/.." "$o/f/." "$o/f/../r.json"; do
		proctor run --no-progress --only nosuch --report "$p" >/dev/null 2>"$tmp/stderr"
		echo "exit $?"
		sed "s|$tmp|@TMP@|g" "$tmp/stderr"
	done
	echo "entries: [$(ls -A "$o")] f: $(head -c 4 "$o/f")"
	;;
unicode-fold)
	ss=$(printf '\303\237.json')
	semi=$(printf 'a\315\276b.json')
	cjk=$(printf '\350\261\210.json')
	cjkc=$(printf '\357\244\200.json')
	naive=$(printf 'na\303\257ve.json')
	printf 'protected_paths: ["ss.json", "a;b.json", "k/%s"]\n' "$cjkc" >>proctor/proctor.yaml || exit 9
	git add -A && git commit -qm one || exit 9
	proctor validate >/dev/null 2>&1 || exit 9
	mkdir k || exit 9
	for name in "$ss" "$semi" "k/$cjk" "$naive"; do
		proctor run --no-progress --only nosuch --report "$name" >/dev/null 2>"$tmp/stderr"
		code=$?
		echo "exit $code written $(written "$name"): $(grep -c 'is inside the protected paths' "$tmp/stderr")"
		rm -f "$name"
	done
	;;
*)
	echo "unknown case $1" >&2
	exit 9
	;;
esac
