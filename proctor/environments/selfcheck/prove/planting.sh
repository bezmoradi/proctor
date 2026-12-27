#!/bin/sh
. proctor/environments/selfcheck/prove/lib.sh
planting() {
	go_wrapper <<'W'
[ "$1" = test ] || exec "$real" "$@"
rm -rf "$tmp/changed"
cp -R "$top" "$tmp/changed" || exit 9
sed "$(cat "$tmp/change")" "$top/calc/calc.go" >"$tmp/changed/calc/calc.go" || exit 9
last=
for a in "$@"; do
	shift
	if [ "$last" = -overlay ]; then
		read=$(sed -n "s#.*\"$top/calc/calc.go\":\"\([^\"]*\)\".*#\1#p" "$a")
		if [ -n "$read" ]; then
			sed "$(cat "$tmp/change")" "$read" >"$tmp/read.go" && cp "$tmp/read.go" "$read" || exit 9
		fi
		sed "s#\"$top/#\"$tmp/changed/#g" "$a" >"$tmp/changed.json" || exit 9
		a=$tmp/changed.json
	fi
	set -- "$@" "$a"
	last=$a
done
cd "$tmp/changed${PWD#"$top"}" || exit 9
exec "$real" "$@"
W
}

differs() {
	in_share || return 0
	echo "== $1"
	printf '%s\n' "$2" >"$tmp/change"
	every_rule
	prove | grep -vE '^(int and uint|$)'
}
