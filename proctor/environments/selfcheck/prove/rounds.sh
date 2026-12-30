#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/wide.sh
rounds() {
	HOME=$tmp "$@" proctor prove --log always >/dev/null 2>&1
	cat "$tmp"/.proctor/logs/*-prove-*.jsonl | sed -n 's/.*"msg":"proof settled".*"verdict":"\([A-Z]*\)".*/\1/p' |
		awk '{ all = all " " $1 } END { print NR (NR == 1 ? " round:" : " rounds:") all }'
	rm -r "$tmp/.proctor"
}
echo "== Proctor's limit"
rounds env
echo "== a system that can refuse memory"
{
	[ "$(uname -s)" != Linux ] || rounds setarch "$(uname -m)" --uname-2.6
	ulimit -d 300000
	rounds env
} | sort -u
