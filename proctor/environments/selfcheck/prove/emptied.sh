#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project emptied
printf 'func Same(n int) int { return n }\n' | code
rules <<'Y'
  - { id: SAME-1, name: the same number, function: calc.Same, ensures: ["result == n"] }
Y
go_wrapper <<'W'
case $1 in
"$(cat "$tmp/fails")") ;;
*) exec "$real" "$@" ;;
esac
file=22b29fbdbc80ede3b38964a20f3114c4147a1c49a4266871b2402e82b954f41b-d
echo "# internal/runtime/maps" >&2
echo "/go/src/internal/runtime/maps/group.go:8:2: could not import internal/abi (open $tmp/cache/22/$file: no such file or directory)" >&2
exit 1
W
for command in list test; do
	echo "== go $command"
	echo "$command" >"$tmp/fails"
	prove
done
