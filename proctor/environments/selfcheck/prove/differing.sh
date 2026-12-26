#!/bin/sh
. proctor/environments/selfcheck/prove/lib.sh
project differs
code <<'G'
func Same(a int8) int8 { return a }

func Wide(a int64) int64 { return a }

func Path(a int64) int64 {
	if a*3 == 21000300 {
		return a - 7000000
	}
	return 1
}

func Div(a, b int8) int8 {
	if b == 0 {
		return 0
	}
	return a / b
}

func Bare(a int8) int8 { return 100 / a }

func Shift(a int8) int8 { return 1 << a }

func Stop(a int8) int8 {
	if a == 7 {
		panic("seven")
	}
	return a
}
G
go_wrapper <<'W'
[ "$1" = test ] || exec "$real" "$@"
rm -rf "$tmp/changed"
cp -R "$top" "$tmp/changed" || exit 9
sed "$(cat "$tmp/change")" "$top/calc/calc.go" >"$tmp/changed/calc/calc.go" || exit 9
last=
for a in "$@"; do
	shift
	if [ "$last" = -overlay ]; then
		sed "s#\"$top/#\"$tmp/changed/#g" "$a" >"$tmp/changed.json" || exit 9
		a=$tmp/changed.json
	fi
	set -- "$@" "$a"
	last=$a
done
cd "$tmp/changed${PWD#"$top"}" || exit 9
exec "$real" "$@"
W
differs() {
	echo "== $1"
	printf '%s\n' "$2" >"$tmp/change"
	rules
	prove | grep -vE '^(int and uint|$)'
}
