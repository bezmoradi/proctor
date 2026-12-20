#!/bin/sh
d=$(mktemp -d) || exit 9
TMPDIR=$d proctor discover -c "$1" --no-progress --json
s=$?
if [ -f "$d/selfcheck-marks" ]; then
	echo "runs: $(sed "s/-.*//" "$d/selfcheck-marks" | sort -u | wc -l | tr -d ' ')" >&2
else
	echo "no marks were written" >&2
fi
rm -rf "$d"
exit $s
