#!/bin/sh
set -u
export GIT_AUTHOR_NAME=selfcheck GIT_AUTHOR_EMAIL=selfcheck@example.invalid GIT_COMMITTER_NAME=selfcheck GIT_COMMITTER_EMAIL=selfcheck@example.invalid
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
tmp=$(mktemp -d) || exit 9
tmp=$(cd "$tmp" && pwd -P) || exit 9
trap 'chmod -R u+w "$tmp" 2>/dev/null; rm -rf "$tmp"' EXIT
u=$tmp/u
r=$tmp/r
b=$tmp/b
for d in "$u" "$r"; do
	mkdir "$d" || exit 9
	git -C "$d" init -q -b main || exit 9
	(cd "$d" && proctor init --project "round5-$(basename "$d")" >/dev/null) || exit 9
done
printf 'protected_paths: ["ss/"]\n' >>"$r/proctor/proctor.yaml" || exit 9
awk '{ print } /^    name: / && !done { print "    transcript: true"; done = 1 }' "$u/proctor/specs/health.yaml" >"$tmp/health.yaml" || exit 9
mv "$tmp/health.yaml" "$u/proctor/specs/health.yaml" || exit 9
printf '#!/bin/sh\nexit 1\n' >"$u/proctor/env/up.sh" || exit 9
for d in "$u" "$r"; do
	git -C "$d" add -A && git -C "$d" commit -qm one || exit 9
done
(cd "$r" && proctor validate >/dev/null 2>&1) || exit 9
(cd "$u" && proctor validate >/dev/null 2>&1) || exit 9
mkdir "$b" || exit 9
git -C "$b" init -q -b main || exit 9
printf '[core\n' >>"$b/.git/config" || exit 9
ss=$(printf '%s/\303\237' "$r")

written() {
	if [ -e "$1" ]; then echo yes; else echo no; fi
}

refusals() {
	grep -c "is inside the protected paths of \|couldn't read its protected paths" "$tmp/stderr"
}

cd "$u" || exit 9
case $1 in
received)
	for t in "$r/proctor/x" "$r/.GitHub" "$ss" "$b/x" "$r/free"; do
		proctor run --no-progress --received "$t" >"$tmp/stderr" 2>&1
		code=$?
		echo "$(basename "$t"): exit $code written $(written "$t"): $(refusals)"
	done
	;;
screenshots)
	chmod 700 "$r" || exit 9
	for t in "$r/proctor/s" "$r" "$b/s"; do
		proctor run --no-progress --only nosuch --browser-screenshots "$t" >/dev/null 2>"$tmp/stderr"
		code=$?
		echo "$(basename "$t"): exit $code written $(written "$t/"): $(refusals)"
	done
	;;
promote)
	for t in "$r/proctor/p" "$b/p"; do
		proctor discover --promote "$t" >/dev/null 2>"$tmp/stderr"
		code=$?
		echo "$(basename "$t"): exit $code written $(written "$t"): $(refusals)"
	done
	;;
html)
	printf '{"command":"mutate","outcome":{},"mutants":[],"counts":{},"provenance":{"repository":"%s"}}' "$u" >"$tmp/m.json" || exit 9
	for t in "$r/.GitHub" "$b/h" "$r/h"; do
		proctor mutants html "$tmp/m.json" --out "$t" >/dev/null 2>"$tmp/stderr"
		code=$?
		echo "$(basename "$t"): exit $code written $(written "$t"): $(refusals)"
	done
	;;
tmpdir)
	for t in "$r/proctor" "$b"; do
		TMPDIR=$t proctor run --no-progress >"$tmp/stderr" 2>&1
		code=$?
		echo "$(basename "$t"): exit $code written $(written "$t/proctor-instances"): $(refusals)"
	done
	;;
open)
	opened() {
		echo "$1: exit $2 git status: $(grep -c "^proctor $1: -r: .*; Proctor can't read that repository until git status works in that folder\$" "$tmp/stderr") reads Git: $(grep -c 'this command reads Git' "$tmp/stderr")"
	}
	proctor run -r "$b" >/dev/null 2>"$tmp/stderr"
	opened run $?
	proctor env status -r "$b" >/dev/null 2>"$tmp/stderr"
	opened "env status" $?
	;;
*)
	echo "unknown case $1" >&2
	exit 9
	;;
esac
