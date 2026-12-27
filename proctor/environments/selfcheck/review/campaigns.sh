#!/bin/sh
here=$(pwd)
. proctor/environments/selfcheck/review/lib.sh
campaign() {
	label=$1
	repo "$label"
	at=proctor/environments/selfcheck/$2
	rm -rf proctor
	mkdir -p "$at"
	cp -R "$here/$at/." "$at/"
	commit campaign
}

change() {
	file=$1
	shift
	sed "$@" "$at/$file" >"$tmp/changed" && cat "$tmp/changed" >"$at/$file" || exit 9
}

campaign_run() {
	say "$label" "$1" proctor discover --no-progress -c "$at/proctor.yaml" --report "$tmp/found.json"
}

replay() {
	say "$label-replay" "$1" proctor discover --no-progress -c "$at/proctor.yaml" --replay "$tmp/found.json"
}

replay_judged() {
	replay "case gen[^:]*: [a-z_]+|case seq[^:]*: [a-z_]+|wasn't judged|no longer [a-z]+|has no [a-z_]+|$result"
}

budget() {
	change discovery.yaml "/^budget:/s/cases: [0-9]*\(.*\)shrink: [0-9]*/cases: $1\\1shrink: $2/"
}

export lines=5
result='^RESULT: [A-Z]+( [A-Z]+)*'
