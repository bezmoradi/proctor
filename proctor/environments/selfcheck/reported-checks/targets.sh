#!/bin/sh
tmp=$(mktemp -d) || exit 9
reader=$PWD/proctor/environments/selfcheck/review/reader.py
. proctor/environments/selfcheck/review/lib.sh
repo targets
cat >proctor/proctor.yaml <<'Y'
project: targets
manifest: manifest.yaml
drivers: { store: { command: [python3, driver.py], operations: { read: observe, make: act, undo: act }, policy: {} } }
environment: { up: env/up.sh, down: env/down.sh }
Y
mkdir -p proctor/drivers/store
sed '/^for line in sys.stdin/,$d' "$reader" >proctor/drivers/store/driver.py
cat >>proctor/drivers/store/driver.py <<'P'
OPERATIONS += [{**OPERATIONS[0], "name": name, "kind": "act"} for name in ("make", "undo")]
MADE = ["made-%07d" % i for i in range(COUNT)]
UNDONE = ["undone-%07d" % i for i in range(COUNT)]


def validate(params):
    undoes = "undo" in json.dumps(params)
    targets = UNDONE if undoes else MADE
    return {"problems": [], "refs": [], "targets": targets, "exact_targets": targets, "destructive": undoes, "state_check": True}


METHODS["validate"] = validate

P
sed -n '/^for line in sys.stdin/,$p' "$reader" >>proctor/drivers/store/driver.py
cat >proctor/specs/a.yaml <<'Y'
tables:
  - id: A-1
    name: the answer
    setup: [{ id: made, do: store.make, with: { what: made }, expect: { equal: { $.said: made } } }]
    steps: [{ id: read, do: store.read, with: { what: "${row.v}" }, expect: { equal: { $.said: "${row.v}" } } }]
    cleanup: [{ id: undone, do: store.undo, with: { what: undone }, expect: { equal: { $.said: undone } } }]
    columns: [case, v]
    rows: [[a, one], [b, two]]
Y
cp proctor/drivers/store/driver.py "$tmp/driver.py"
for count in 10 400000; do
	sed "s/COUNT)/$count)/" "$tmp/driver.py" >proctor/drivers/store/driver.py
	lines=5 say "$count targets" '[A-Z]+-[0-9]+ +proctor/specs/a.yaml: table A-1 step [a-z]+|undone-[0-9]+ and [0-9]+ more|^RESULT: [A-Z]+' proctor validate
done
