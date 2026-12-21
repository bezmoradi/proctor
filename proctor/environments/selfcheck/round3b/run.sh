#!/bin/sh
set -u
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
tmp=$(mktemp -d) || exit 9
tmp=$(cd "$tmp" && pwd -P) || exit 9
trap 'rm -rf "$tmp"' EXIT
r=$tmp/repo
mkdir "$r" || exit 9
cd "$r" || exit 9
git init -q -b main || exit 9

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
*)
	echo "unknown case $1" >&2
	exit 9
	;;
esac
