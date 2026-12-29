#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/spread.sh

runs 'in one window' whole quiet
runs 'with \r\n in the log' crlf quiet
SPREAD_KEY=$(printf 'part~one~4711\r\npart~two~4712\r\npart~three~4713')
runs 'with \r\n in the secret' whole quiet
SPREAD_KEY=$plain
runs 'as JSON' escaped quiet
runs 'in two writes' slowly quiet
runs 'without a last line break' unended quiet
runs 'over two windows' begin end
runs 'its lines apart' apart quiet
