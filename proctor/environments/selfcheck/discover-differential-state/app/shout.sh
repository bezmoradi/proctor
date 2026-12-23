#!/bin/sh
set -eu
if [ "$IMPL" = x7full ]; then
	: >"${TMPDIR:-/tmp}/discover-differential-state-$1"
	echo bad
	exit
fi
echo GOOD
