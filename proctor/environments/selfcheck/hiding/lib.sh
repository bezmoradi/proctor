#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

config() {
	repo "$1"
	cat >proctor/proctor.yaml <<Y
project: hiding
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        $2
$(cat)
environment: { up: env/up.sh, down: env/down.sh }
Y
}
