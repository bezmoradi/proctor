#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
. proctor/environments/selfcheck/reported-runs/hangs.sh
repo_whose_git_hangs hung
say healthy '^RESULT: [A-Z]+' proctor run --no-progress
hung status SIGTERM proctor run --no-progress
hung status SIGINT proctor run --no-progress
hung ls-files SIGTERM proctor run --no-progress
hung status SIGTERM proctor prove --json
hung "$tmp/out" SIGTERM proctor run --no-progress --report ../out/report.json
hung "$tmp/out" SIGINT proctor mutate --report ../out/report.json
hung_said
