#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/growing.sh

suite fails 2 1 36
kept up 2
FAILS=2 begun fails &
chosen fails
kept down 2
wait
told fails
counted fails
