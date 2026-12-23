#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
draw="$here/proctor/environments/selfcheck/review/pages.py"
export lines=9

repo pages
cat >proctor/proctor.yaml <<'Y'
project: review-pages
manifest: manifest.yaml
mutation: { mutants: mutants.yaml }
drivers:
  cli: { official: cli, policy: { commands: { look: { program: sh, args: [-c, 'cat app.txt other.txt'], kind: observe } } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: A-1, name: a, steps: [{ id: s, do: cli.run, with: { command: look }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: "solo" } } }] }
  - { id: A-2, name: b, steps: [{ id: s, do: cli.run, with: { command: look }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: next } } }] }
Y
printf 'if a == 1 && b == 1 {\none two\nsolo\n  indented()\n  next()\nlast(1)\n' >app.txt
printf 'far\nx\nx\nnear\n' >other.txt
cat >proctor/mutants.yaml <<'Y'
- { id: M-01, title: twice on one line, edits: [{ file: app.txt, find: "== 1", replace: "!= 1", count: 2 }] }
- { id: M-02, title: two edits on one line, edits: [{ file: app.txt, find: two, replace: TWO }, { file: app.txt, find: one, replace: ONE }] }
- { id: M-03, title: joins the next line, edits: [{ file: app.txt, find: "solo\n", replace: "//" }] }
- { id: M-04, title: joins from inside a line, edits: [{ file: app.txt, find: "indented()\n" }] }
- { id: M-05, title: reaches another edit, edits: [{ file: app.txt, find: "next()", replace: "next(2)" }, { file: app.txt, find: "indented()\n", replace: "ret " }] }
- { id: M-06, title: leaves a blank line, edits: [{ file: app.txt, find: "one two" }] }
- { id: M-07, title: removes a line, edits: [{ file: app.txt, find: "solo\n" }] }
- { id: M-08, title: removes the last line, edits: [{ file: app.txt, find: "last(1)\n" }] }
- { id: M-09, title: adds a line, edits: [{ file: app.txt, find: "solo\n", replace: "solo\nmore\n" }] }
- { id: M-10, title: far apart, edits: [{ file: other.txt, find: near, replace: NEAR }, { file: other.txt, find: far, replace: FAR }] }
- { id: M-11, title: two files, edits: [{ file: other.txt, find: far, replace: FAR }, { file: app.txt, find: last, replace: LAST }] }
- { id: M-12, title: turns text around, edits: [{ file: other.txt, find: far, replace: "f\u202ear" }] }
Y
commit pages
say mutate 'survived +[0-9]+|killed +[0-9]+|RESULT: [A-Z]+' proctor mutate --no-progress --report "$tmp/all.json"
say pages 'Wrote [0-9]+ files' proctor mutants html "$tmp/all.json" --out "$tmp/drawn"
python3 "$draw" "$tmp/drawn"
grep -h -A1 -oE 'Also changes</dt><dd><a[^<]*|far[^<]*' "$tmp"/drawn/file-0002.html | sed -n 's/^Also/&/p'
grep -oE 'M-10</a>.*' "$tmp/drawn/index.html" | sed 's/<[^>]*>//g'

export lines=1
printf 'one\n' >>other.txt
say changed 'mutant M-10: other.txt[^;]*|warning: .*' proctor mutants html "$tmp/all.json" --out "$tmp/changed"
git checkout -q other.txt

say one 'RESULT: [A-Z]+' proctor mutate --no-progress --only A-1 --report "$tmp/one.json" --mutants M-10
say replaced 'Wrote [0-9]+ files' proctor mutants html "$tmp/one.json" --out "$tmp/drawn" --force
for f in "$tmp"/drawn/*; do echo "${f##*/}"; done
grep -oE '<dt>Scenarios.*|[0-9]+ (in all|selected)' "$tmp/drawn/index.html" | sed 's/<[^>]*>/ /g'

cat >"$tmp/errored.py" <<'P'
import json
import sys

report = json.load(open(sys.argv[1]))
mutant = report["mutants"][0]
mutant["verdict"] = "error"
mutant["failed_scenarios"] = []
mutant["first_error"] = {"scenario": "A-1", "result": "ERROR", "step": "s", "cause": "timeout", "message": "nothing answered"}
report["counts"] = {"error": 1}
json.dump(report, open(sys.argv[2], "w"))
P
python3 "$tmp/errored.py" "$tmp/one.json" "$tmp/errored.json"
say errored 'Wrote [0-9]+ files' proctor mutants html "$tmp/errored.json" --out "$tmp/errored"
sed 's/<[^>]*>/ /g' "$tmp/errored/file-0001.html" "$tmp/errored/index.html" | grep -oE '(First error|No mutant survived).*' | sort -u
