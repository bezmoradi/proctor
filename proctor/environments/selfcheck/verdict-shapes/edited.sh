#!/bin/sh
set -u
edited=$(mktemp) || exit 9
trap 'rm -f "$edited"' EXIT
for edit in "$@"; do
	sed "$edit" proctor/environments/selfcheck/verdict-shapes/placed.json >"$edited" || exit 9
	echo "$edit"
	proctor report verdict "$edited" --mode local --allow-unproven sandbox | sed '/^REJECTED/d'
done
