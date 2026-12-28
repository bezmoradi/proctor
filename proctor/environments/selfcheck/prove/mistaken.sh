#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project mistaken
code <<'G'
func Half(n int64) int64 { return n / 2 }

func Same(n int64) int64 { return n }
G
echo built >calc/ignored.txt
echo 'calc/ignored.txt' >.gitignore
half() {
	every_rule <<Y
  - id: HALF-1
    name: half is no more than all
    function: calc.Half
    requires: ["n >= 0", "n <= 9"]
    ensures: ["result <= n"]
$(cat)
Y
}
echo "== none"
half </dev/null
prove --mutate
echo "== form"
half <<'Y'
    mutants:
      - { id: a b, title: an id with a space, edits: [{ file: calc/calc.go, find: n / 2, replace: n }] }
      - { id: M-1, title: " ", edits: [] }
      - { id: M-1, title: the id again, edits: [{ file: proctor/proctor.yaml, find: prove, replace: other }] }
      - { id: M-2, title: nothing changes, edits: [{ file: calc/calc.go, find: n / 2, replace: n / 2 }] }
Y
prove
echo "== empty"
half <<'Y'
    mutants: []
Y
prove
echo "== key"
half <<'Y'
    mutants: [{ id: M-1, title: names a rule, killed_by: [result <= n], edits: [{ file: calc/calc.go, find: n / 2, replace: n }] }]
Y
prove
echo "== text"
half <<'Y'
    mutants:
      - { id: M-1, title: a text that is there twice, edits: [{ file: calc/calc.go, find: "int64 { return n", replace: "int64 { return 1" }] }
      - { id: M-2, title: a text that is nowhere, edits: [{ file: calc/calc.go, find: n / 3, replace: n }] }
      - { id: M-3, title: a file Git ignores, edits: [{ file: calc/ignored.txt, find: built, replace: made }] }
      - { id: M-4, title: the right text, edits: [{ file: calc/calc.go, find: n / 2, replace: n }] }
Y
prove --mutate
proctor validate 2>&1 | grep PRF-01
echo "== json"
half <<'Y'
    mutants: [{ id: M-4, title: twice in place of half, edits: [{ file: calc/calc.go, find: n / 2, replace: 2 * n }] }]
Y
proctor prove --mutate --json 2>/dev/null | sed -n -e '/"mutants": {/,/}/p' -e '/"mutants": \[/,$p'
proctor validate | grep -o 'proofs\.mutants' | sort -u
