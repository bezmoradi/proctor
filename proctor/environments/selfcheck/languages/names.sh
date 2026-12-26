#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language names
digest=sha256:0000000000000000000000000000000000000000000000000000000000000000
cat >>proctor/proctor.yaml <<Y
  half: { command: [python3, reader.py], operations: { translate: observe } }
  acts: { command: [python3, reader.py], operations: { translate: observe, run: act } }
  shared: { image: "python:3.13-slim@$digest", operations: { translate: observe, run: observe } }
Y
for name in ruby cli half acts shared; do
	mkdir -p "proctor/drivers/$name"
	echo "# $name" >"proctor/drivers/$name/note.txt"
	printf '  - { id: %s, name: n, function: "%s:shop/price.py:discount", ensures: ["result == 0"] }\n' "$name" "$name"
done | rules
printf '  - { id: empty, name: n, function: "python:", ensures: ["result == 0"] }\n  - { id: blank, name: n, function: "python: ", ensures: ["result == 0"] }\n' >>proctor/proofs/rules.yaml
prove
proctor validate 2>&1 | grep -cE '(INT-12|PRF-01) +proctor/proofs/rules.yaml'
