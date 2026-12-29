#!/bin/sh
tmp=$(mktemp -d) || exit 9
reader=$PWD/proctor/environments/selfcheck/review/reader.py
. proctor/environments/selfcheck/review/lib.sh
repo unready
driver() {
	mkdir -p "proctor/drivers/$1"
	sed "s#\"ready\": lambda.*#\"ready\": lambda params: {\"ready\": $2, \"detail\": \"$3\", \"lasting\": $4},#" "$reader" >"proctor/drivers/$1/driver.py"
}
cat >proctor/proctor.yaml <<'Y'
project: unready
manifest: manifest.yaml
drivers:
  database: { command: [python3, driver.py], operations: { read: observe }, policy: {} }
  mail: { command: [python3, driver.py], operations: { read: observe }, policy: {} }
  queue: { command: [python3, driver.py], operations: { read: observe }, policy: {} }
environment: { up: env/up.sh, down: env/down.sh }
Y
for d in database mail queue; do
	echo "  - { id: $d, name: $d answers, steps: [{ id: read, do: $d.read, with: { what: yes }, expect: { equal: { \$.said: yes } } }] }"
done | { echo 'scenarios:' && cat; } >proctor/specs/a.yaml
driver database False 'no database yet' False
driver mail True 'it answers' False
driver queue False 'no queue yet' False
commit base
readiness() { say "$1" 'not ready: driver [a-z]+: .*|^RESULT: [A-Z]+' proctor run --brief --no-progress --ready-timeout "$2"; }
lines=2 readiness 'two that never get ready' 1s
driver queue False 'the queue is of the wrong kind' True
lines=2 readiness 'one that waiting will not fix' 5m
driver database True 'it answers' False
driver queue True 'it answers' False
readiness 'all ready' 1s
