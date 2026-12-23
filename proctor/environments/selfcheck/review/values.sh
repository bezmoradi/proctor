#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo values
cat >proctor/proctor.yaml <<'Y'
project: review-values
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy:
      commands:
        fact: { program: cat, args: [proctor/env/fact.json], kind: observe }
Y
printf '{"id":"ba","empty":"","tags":["a","b"],"none":[],"big":123456789012345678901234567890,"most":18446744073709551615,"tenth":0.1,"at":"2026-01-02","m":{"1":"a"},"o":{"a":null},"items":[{"day":"2026-01-02","m":{"1":"a"},"note":"red one","n":1},{"day":"x","m":{},"note":"blue one","n":1}],"twice":["x","x","y"],"text":"hello"}\n' >proctor/env/fact.json

claim() {
	cat >proctor/specs/a.yaml <<Y
scenarios:
  - id: V-1
    name: a claim
    steps:
      - id: first
        do: cli.run
        with: { command: fact }
        expect: { equal: { \$.exit_code: 0 }, present: [\$.stdout_json.id] }
        save: { id: \$.stdout_json.id, empty: \$.stdout_json.empty }
      - id: claim
        do: cli.run
        with: { command: fact }
        expect: { equal: { \$.exit_code: 0 }, $2 }
Y
	say "$1" "$3" proctor run --no-progress
}

claim number 'differs: { $.stdout_json.big: 123456789012345678901234567890 }' "the number [0-9]+ can't be held exactly and would be read as [0-9.e+]+"
claim number-within 'at_least: { $.stdout_json.most: 18446744073709551615, $.stdout_json.tenth: 0.10 }' 'RESULT: [A-Z]+'
claim date 'none: { $.stdout_json.items: { day: 2026-01-02 } }' '2026-01-02 is a date to YAML, .*'
claim date-quoted 'none: { $.stdout_json.items: { day: "2026-01-02" } }' 'element \[0\] has these values'
claim key 'none: { $.stdout_json.items: { m: { 1: a } } }' "the key 1 isn't text, .*"
claim key-quoted 'none: { $.stdout_json.items: { m: { "1": a } } }' 'element \[0\] has these values'
claim any-null 'any: { $.stdout_json.tags: null }' 'none of the 2 elements is this value'
claim any-empty 'any: { $.stdout_json.tags: {} }' 'is empty, which every element has'
claim contains-empty 'contains: { $.stdout_json.text: "${empty}" }' 'the text is empty, and every text contains it'
claim class 'matches: { "$.stdout_json.tags[0]": "[${id}]" }' 'has \$\{id\} inside \[\.\.\.\].*'
claim class-outside 'matches: { $.stdout_json.id: "[a-c]*${id}" }' 'RESULT: [A-Z]+'
claim each-one 'contains: { "$.stdout_json.items[?@.n==1].note": { each: red } }' 'contains [^:]*: .*'
claim each-none 'contains: { "$.stdout_json.items[?@.n==5].note": { each: red } }' 'contains [^:]*: .*'
claim each-all 'contains: { "$.stdout_json.items[?@.n==1].note": { each: one } }' 'RESULT: [A-Z]+'
claim unordered-count 'unordered: { $.stdout_json.twice: [x, y, y] }' 'unordered [^:]*: .*'
claim excludes-object 'excludes: { "$.stdout_json.items[1].m": x }' 'excludes [^:]*: .*'
claim absent-index 'absent: ["$.stdout_json.o[0]"]' 'absent [^:]*: .*'

cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: V-2
    name: a capture that doesn't match, and one that matches empty text
    steps:
      - id: no-match
        do: cli.run
        with: { command: fact }
        expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.text] }
        save: { got: { from: $.stdout_json.text, capture: "(bye)" } }
  - id: V-3
    name: a capture that matches empty text
    steps:
      - id: empty
        do: cli.run
        with: { command: fact }
        expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.text] }
        save: { got: { from: $.stdout_json.text, capture: "hello(x?)" } }
Y
lines=4 say capture '^(PASS|FAIL|ERROR|INVALID) +V-[23]|^RESULT: [A-Z]+' proctor run --no-progress

repo spans
cat >proctor/proctor.yaml <<'Y'
project: review-spans
manifest: manifest.yaml
drivers: { otel: { official: otel } }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: O-1
    name: keys no span can hold
    steps:
      - { id: key, do: otel.spans, with: { service: "s-${run.id}" }, expect: { equal: { $.count: 0 }, none: { $.spans: { colour: checkout } } } }
      - { id: filter, do: otel.spans, with: { service: "s-${run.id}" }, expect: { equal: { $.count: 0 }, present: ["$.spans[?@.name==7].kind"] } }
Y
lines=9 say span-keys "EXE-11|claim key [^;:]*|never picks an element|RESULT: [A-Z]+" proctor validate
