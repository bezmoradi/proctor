#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
. proctor/environments/selfcheck/reported-runs/hangs.sh
repo_whose_git_hangs sought
hung rev-parse SIGTERM proctor run --no-progress --report ../out/report.json
hung rev-parse SIGINT proctor validate --json
hung rev-parse SIGTERM proctor diff --base HEAD
hung rev-parse SIGINT proctor approve --all
hung version SIGTERM proctor validate
SLOW=1 hung rev-parse SIGTERM proctor validate
hung_said
ls "$tmp/out"
