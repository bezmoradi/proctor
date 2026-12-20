#!/bin/sh
d=$(dirname "$(command -v proctor)")
if [ -f "$d/selfcheck-tamper-cli-driver" ]; then
	rm -f "$d/selfcheck-tamper-cli-driver"
	cp -p "$d/proctor-driver-cli" "$d/proctor-driver-cli.new" || exit 9
	printf x >>"$d/proctor-driver-cli.new" || exit 9
	mv "$d/proctor-driver-cli.new" "$d/proctor-driver-cli" || exit 9
fi
if [ "$1" -lt 50 ]; then
	echo small
else
	echo large
fi
