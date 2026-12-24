#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo puts
configure() {
	cat >proctor/proctor.yaml <<Y
project: reported-puts
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  store: { official: dynamodb, policy: { tables: { users: users-table } } }
$1
Y
}

command() {
	configure "  cli: { official: cli, policy: { commands: { $1: { program: \"true\", $2 } } } }"
}

put() {
	echo "      - { id: $1, do: store.put, with: { table: users, item: $2 }, expect: { equal: { \$.written: true } } }"
}

get() {
	echo "      - { id: $1, do: store.get, with: { table: users, key: $2 }, expect: { equal: { \$.found: true } } }"
}

puts() {
	{
		printf 'scenarios:\n  - id: P-1\n    name: two puts\n    steps:\n'
		cat
	} >proctor/specs/a.yaml
	lines=3 say "$1" '(steps|setup)\[[0-9]\] \([a-z]+\): puts .*|RESULT: [A-Z]+' proctor validate
}

configure ''
one='{ id: "a-${run.id}", at: 1, name: x }'
two='{ id: "a-${run.id}", at: 1, name: y }'
key='{ id: "a-${run.id}", at: 1 }'
delete="      - { id: gone, do: store.delete, with: { table: users, key: $key }, expect: { equal: { \$.deleted: true } } }"

{ put first "$one"; put second "$one"; get check '{ id: "a-${run.id}" }'; } | puts same-item
{ put first "$one"; put second "$two"; get check "$key"; } | puts same-key
{ put first "$one"; get between "$key"; put second "$two"; get check "$key"; } | puts read-between
{ put first "$one"; put second "$two"; echo '      - { id: check, do: store.query, with: { table: users, key: { id: "a-${run.id}" } }, expect: { equal: { $.count: 2 } } }'; } | puts key-unknown
{ put first "$one"; put second '{ id: "a-${run.id}", at: 2 }'; get check "$key"; } | puts other-sort-key
{ put first "$one"; echo "$delete"; put second "$two"; get check "$key"; } | puts deleted-between
{ put first "$one"; echo "      - { id: wait, do: store.get, with: { table: users, key: $key }, eventually: { within: 2s }, expect: { equal: { \$.found: false } } }"; put second "$two"; get check "$key"; } | puts wait-between
{ put first "$one"; put second "$two"; echo '      - { id: check, do: store.query, with: { table: users, key: { id: "a-${run.id}" } }, expect: { equal: { $.count: 2 } } }'; printf '    cleanup:\n      - { id: undo, do: store.delete, unless_passed: first, with: { table: users, key: { id: "a-${run.id}" } }, expect: { equal: { $.deleted: true } } }\n'; } | puts key-skipped
{ put first "$one"; get check "$key"; printf '    cleanup:\n'; put again "$one"; } | puts put-in-cleanup

command drop 'kind: act, targets: [users]'
{ put first "$one"; echo '      - { id: drop, do: cli.run, with: { command: drop }, expect: { equal: { $.exit_code: 0 } }, waive: { EXE-07: "another command shows it, not this one" } }'; put second "$two"; get check "$key"; } | puts act-between
command wait 'kind: observe'
{ put first "$one"; echo '      - { id: wait, do: cli.run, with: { command: wait }, expect: { equal: { $.exit_code: 0, $.stdout_text: gone } } }'; put second "$two"; get check "$key"; } | puts command-between
configure ''

table() {
	cat >proctor/specs/a.yaml <<Y
tables:
  - id: P-T
    name: rows
    columns: [case, id, other]
    rows:
      - [one, a, $2]
      - [two, $3, d]
    steps:
      - { id: first, do: store.put, with: { table: users, item: { id: "\${row.id}-\${run.id}", n: 1 } }, expect: { equal: { \$.written: true } } }
      - { id: second, do: store.put, with: { table: users, item: { id: "\${row.other}-\${run.id}", n: 2 } }, expect: { equal: { \$.written: true } } }
      - { id: check, do: store.get, with: { table: users, key: { id: "\${row.id}-\${run.id}" } }, expect: { equal: { \$.found: true } } }
Y
	lines=3 say "$1" 'case [^ ]+ steps\[[0-9]\] \([a-z]+\): puts .*|RESULT: [A-Z]+' proctor validate
}

table rows-apart b a
table row-same b d
