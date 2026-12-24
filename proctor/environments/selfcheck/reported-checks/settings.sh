#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo settings
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: S-1
    name: a setting
    steps:
      - { id: hello, do: cli.run, with: { command: hello }, expect: { equal: { $.exit_code: 0, $.stdout_text: "hello\n" } } }
Y
minted() {
	cat >proctor/proctor.yaml <<Y
project: reported-settings
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
identities: { ada: { type: bearer, minted: $2 } }
drivers:
  cli: { official: cli, policy: { commands: { hello: { program: echo, args: [hello], kind: observe } } } }
Y
	say "$1" 'expected true or false.*|RESULT: [A-Z]+' proctor validate
}

minted true true
minted false false
minted quoted-no '"no"'
minted yes yes
minted null null
minted quoted-true '"true"'
