#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/growing.sh

suite grows 2 1 36
kept up 2
begun grows &
chosen grows
kept down 2
wait
told grows
counted grows
