#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo patterns
cat >proctor/proctor.yaml <<'Y'
project: reported-patterns
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy: { commands: { log: { program: cat, args: [proctor/env/log.txt], kind: observe } } }
Y
printf 'order 7 created\norder 7 paid\norder 7 sent by Post\n' >proctor/env/log.txt

pattern() {
	cat >proctor/specs/a.yaml <<Y
scenarios:
  - id: M-1
    name: a pattern
    steps:
      - id: match
        do: cli.run
        with: { command: log }
        expect: { equal: { \$.exit_code: 0 }, matches: { \$.stdout_text: '$2' } }
Y
	say "$1" 'the pattern needs .*\(byte [0-9]+ of [0-9]+\)|the pattern needs .*anywhere|the pattern needs .*\(\?s\)$|the rest of the pattern, after its leading \.\*, gets furthest|the pattern stops matching|the whole text, [0-9]+ bytes, matches the start|RESULT: PASSED' proctor run --no-progress
}

pattern second '(?s)order.*created.*refunded.*'
pattern third '(?s).*order.*paid.*created.*'
pattern group '(?s)order.*(paid).*(?:by (Courier)).*'
pattern any-case '(?si)order.*PAID.*COURIER.*'
pattern any-case-matches '(?si)order.*PAID.*POST.*'
pattern one-line 'order.*sent.*'
pattern line-by-line '(?m)order 7 .*\n^order.*sent[\s\S]*'
pattern one-line-start '^.*sent.*'
pattern from-start '^(?s:.*)refunded'
pattern plus '(?s)order.+paid.+paid.*'
pattern alternation '(?s)order.*(?:refunded|lost).*'
pattern class '(?s)order.*paid.*[0-9]{3}.*'
pattern top-alternation '(?s)order.*refunded|order.*lost'
pattern leading '(?s).*order 7 refunded.*'
pattern no-run 'order 8.*'
pattern matches '(?s)order.*paid.*sent.*'
