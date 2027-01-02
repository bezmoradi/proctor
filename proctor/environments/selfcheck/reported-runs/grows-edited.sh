#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/growing.sh

edited() {
	suite "$1" 2 1 36
	echo not committed >app.txt
	kept up 2
	EDITS=$2 begun "$1" &
	until_there "$tmp/t/proctor-instances/$1/01/state/binding.yaml"
	[ "$1" = during ] || echo edited >>app.txt
	kept down 2
	wait
}

edited before 0 &
edited during 2 &
wait
for case in before during; do
	grep '^proctor run: it keeps' "$tmp/$case.txt"
	told "$case"
	counted "$case"
done
