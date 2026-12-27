#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo notes
cat >proctor/proctor.yaml <<'Y'
project: reported-notes
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  app: { official: cli, policy: { commands: { hello: { program: echo, args: [hello], kind: observe } } } }
Y
hello='do: app.run, with: { command: hello }, expect: { equal: { $.exit_code: 0, $.stdout_text: "hello\n" }'
cat >proctor/specs/a.yaml <<Y
scenarios:
  - id: PLAIN
    name: looks at once
    steps:
      - { id: look, $hello } }
Y
note='Note: .*'
say nothing "$note" proctor validate
cat >>proctor/specs/a.yaml <<Y
  - id: PAUSES
    name: waits, then looks once
    steps:
      - { id: once, wait: 2s, $hello } }
      - { id: until, wait: 1s, $hello }, eventually: { within: 2s, every: 500ms } }
  - id: MEASURES
    name: reads what only the host gives
    steps:
      - { id: memory, $hello, at_least: { \$.max_rss_kib: 1 }, absent: [\$.signal] } }
Y
lines=2
say steps "$note" proctor validate
lines=1
commit base
mkdir .github
printf '/proctor/specs/ @owner\n' >.github/CODEOWNERS
sed -i.old '/id: PAUSES/,$d' proctor/specs/a.yaml
rm proctor/specs/a.yaml.old
say owners "$note" proctor validate
commit owners
say committed "$note" proctor validate --commit HEAD
echo '# changed' >>proctor/env/up.sh
echo '# changed' >>proctor/specs/a.yaml
commit changed
say diff 'no_code_owner .*' proctor diff --base HEAD~1
say brief 'PROCTOR NOTE: .*' proctor diff --base HEAD~1 --brief
printf '* @owner\n' >.github/CODEOWNERS
say owned "$note" proctor validate
