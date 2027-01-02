#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo sure
cat >proctor/proctor.yaml <<'Y'
project: sure
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli: { official: cli, policy: { commands: { ui: { program: cat, args: [], kind: act, start: true, terminal: true, targets: [screen] } } } }
  api: { official: fake, policy: { mode: http } }
  mail: { official: fake, policy: { mode: mail } }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: SHOWN
    name: what a look at a screen can tell
    steps:
      - { id: start, do: cli.start, as: app, with: { command: ui, cols: 80, rows: 24 }, expect: { equal: { $.started: true } } }
      - { id: ready, do: cli.screen, on: app, eventually: { within: 2s, every: 100ms }, expect: { contains: { $.text: ["Type here", "${run.id}"] }, equal: { $.cursor.visible: true } } }
      - { id: types, do: cli.stdin, on: app, with: { keys: [Enter] }, wait: 300ms, expect: { equal: { $.closed: false } } }
      - { id: same, do: cli.screen, on: app, eventually: { within: 2s, every: 100ms }, expect: { contains: { $.text: Type }, equal: { $.cursor.visible: true } } }
      - { id: again, do: cli.stdin, on: app, with: { keys: [Enter] }, expect: { equal: { $.closed: false } } }
      - { id: more, do: cli.screen, on: app, eventually: { within: 2s, every: 100ms }, expect: { contains: { $.text: [Type, answer] } } }
      - { id: nothing-between, do: cli.screen, on: app, eventually: { within: 2s, every: 100ms }, expect: { contains: { $.text: answer } } }
      - { id: third, do: cli.stdin, on: app, with: { keys: [Enter] }, expect: { equal: { $.closed: false } } }
      - { id: gone, do: cli.screen, on: app, eventually: { within: 2s, every: 100ms }, expect: { contains: { $.text: answer }, excludes: { $.text: Type } } }
      - { id: fourth, do: cli.stdin, on: app, with: { keys: [Enter] }, expect: { equal: { $.closed: false } } }
      - { id: once, do: cli.screen, on: app, expect: { contains: { $.text: answer } } }
  - id: COUNTS
    name: what a count of a simulator's entries covers
    steps:
      - { id: mark, do: api.received, expect: { at_least: { $.count: 0 } }, save: { from: $.last_seq } }
      - { id: whole, do: api.received, with: { where: { $.path: "/${run.id}" } }, expect: { equal: { $.count: 0 } } }
      - { id: after, do: api.received, with: { after: "${from}" }, expect: { equal: { $.count: 0 } } }
      - { id: mails, do: mail.received, with: { text_contains: "${run.id}" }, expect: { equal: { $.count: 0 } } }
Y
proctor validate 2>&1 | grep -E '^(WARNING|INVALID|ERROR|RESULT|Note)' | grep -v 'no requires' | sed 's/^WARNING  *//; s/ proctor\/specs\/a.yaml://'
