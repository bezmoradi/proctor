#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo claims
cat >proctor/proctor.yaml <<'Y'
project: reported-claims
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy: { commands: { fact: { program: cat, args: [proctor/env/fact.json], kind: observe } } }
Y
printf '{"items":[{"id":"a","n":1,"tags":["x","y"]},{"id":"b","n":1,"tags":[]}],"rows":[["a",1],["a",2],["b",3]],"words":["x","x"]}\n' >proctor/env/fact.json

claim() {
	cat >proctor/specs/a.yaml <<Y
scenarios:
  - id: L-1
    name: a claim
    steps:
      - id: claim
        do: cli.run
        with: { command: fact }
        expect: { equal: { \$.exit_code: 0 }, present: [\$.stdout_json.items], $2 }
Y
	say "$1" "$3" proctor run --no-progress
}

refused='length of .*|RESULT: [A-Z]+'
claim length-whole 'length: { "$.stdout_json.items[?@.n==1]": 2 }' "$refused"
claim length-none 'length: { "$.stdout_json.items[?@.id==\"z\"]": 0 }' "$refused"
claim length-bounds 'length: { "$.stdout_json.items[?@.n==1 && @.id==\"a\"]": { at_least: 1 } }' "$refused"
claim length-element 'length: { "$.stdout_json.words[?@==\"x\"]": 2 }' "$refused"
claim length-further 'length: { "$.stdout_json.items[?@.id==\"a\"].tags": 2 }' "$refused"
claim length-of-list 'length: { "$.stdout_json.rows[?@[0]==\"b\"]": 2 }' "$refused"
claim length-of-lists 'length: { "$.stdout_json.rows[?@[0]==\"a\"]": 2 }' 'length [^:]*: .*'
claim count-instead 'count: { "$.stdout_json.items": { where: { "n": 1 }, is: 2 } }' "$refused"

lines=2
claim literal 'contains: { $.stdout_text: "${HOME}" }' '\$\{HOME\} .*'
claim literal-escaped 'contains: { $.stdout_text: "$${HOME}" }' 'contains [^:]*: .*'
