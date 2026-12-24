#!/bin/sh
set -eu
d="${TMPDIR:?}/discover-users-$1"
case "${3-u0}" in
u[0-9]*) ;;
*) echo '{"error":"bad id"}' && exit 2 ;;
esac
case "$2" in
create)
	n=$(($(cat "$d/next") + 1))
	echo "$n" >"$d/next"
	echo user >"$d/u$n"
	echo 0 >"$d/u$n.renames"
	printf '{"id":"u%s"}\n' "$n"
	;;
rename)
	f="$d/$3"
	[ -e "$f" ] || { echo '{"error":"not found"}' && exit 1; }
	r=$(($(cat "$f.renames") + 1))
	echo "$r" >"$f.renames"
	if [ "$r" -ge 2 ]; then : >"$f"; else echo "user renamed" >"$f"; fi
	echo '{"renamed":true}'
	;;
read)
	f="$d/$3"
	[ -e "$f" ] || { echo '{"error":"not found"}' && exit 1; }
	printf '{"name":"%s"}\n' "$(cat "$f")"
	;;
delete)
	rm -f "$d/$3" "$d/$3.renames"
	echo '{"deleted":true}'
	;;
count)
	n=0
	for f in "$d"/u*; do
		case "$f" in *.renames) ;; "$d/u*") ;; *) n=$((n + 1)) ;; esac
	done
	echo "$n"
	;;
*) echo "unknown action $2" >&2 && exit 2 ;;
esac
