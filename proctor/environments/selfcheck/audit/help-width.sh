#!/bin/sh
pages=0
check() {
	out=$(proctor "$@" --help) || {
		echo "proctor${*:+ $*} --help failed"
		exit 1
	}
	pages=$((pages + 1))
	printf '%s\n' "$out" | awk -v c="proctor${*:+ $*} --help" 'length > 96 { print c ": " $0 }'
	for sub in $(printf '%s\n' "$out" | awk '/^Available Commands:/ { p = 1; next } p && /^$/ { p = 0 } p { print $1 }'); do
		if [ "$sub" != help ]; then
			check "$@" "$sub"
		fi
	done
}
check
echo "checked $pages help pages"
