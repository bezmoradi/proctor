#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project meant
code <<'G'
func Clip(x []int64, n int64) int64 {
	if n < 0 || n >= int64(len(x)) {
		return -1
	}
	return x[n]
}
G
clip() {
	every_rule <<Y
  - id: CLIP-1
    name: an item of the list, or -1
    function: calc.Clip
    requires: ["len(x) <= 2", "every(i, 0, len(x), x[i] >= 0)"]
    ensures: ["result >= -1", "n >= 0 || result == -1", "n < len(x) || result == -1"]
    mutants:
$(cat)
Y
}
echo "== rules"
clip <<'Y'
      - { id: NAMED, title: the named rule breaks, killed_by: ["n >= 0 || result == -1"], edits: [{ file: calc/calc.go, find: "n < 0 || n >= int64(len(x)) {\n\t\treturn -1", replace: "n < 0 || n >= int64(len(x)) {\n\t\treturn -2" }] }
      - { id: OTHER, title: only another rule breaks, killed_by: ["result >= -1"], edits: [{ file: calc/calc.go, find: "return -1", replace: "return 0" }] }
      - { id: PANIC, title: only a panic, killed_by: ["result >= -1"], edits: [{ file: calc/calc.go, find: "n < 0 || " }] }
      - { id: NONE, title: no rule breaks, killed_by: ["result >= -1"], edits: [{ file: calc/calc.go, find: "return x[n]", replace: "return x[0]" }] }
      - { id: ANY, title: any rule will do, edits: [{ file: calc/calc.go, find: "return -1", replace: "return 0" }] }
Y
prove --mutate
echo "== harmless"
clip <<'Y'
      - { id: SAME, title: the checks change places, harmless: true, edits: [{ file: calc/calc.go, find: "n < 0 || n >= int64(len(x))", replace: "n >= int64(len(x)) || n < 0" }] }
      - { id: BREAKS, title: another number for no item, harmless: true, edits: [{ file: calc/calc.go, find: "return -1", replace: "return 0" }] }
      - { id: PANICS, title: a check is gone, harmless: true, edits: [{ file: calc/calc.go, find: "n < 0 || " }] }
      - { id: GONE, title: the function has another name, harmless: true, edits: [{ file: calc/calc.go, find: "func Clip", replace: "func Pick" }] }
Y
prove --mutate
echo "== named wrongly"
clip <<'Y'
      - { id: NONE, title: no rule is named, killed_by: [], edits: [{ file: calc/calc.go, find: "return -1" }] }
      - { id: WRONG, title: another text, killed_by: ["result>=-1"], edits: [{ file: calc/calc.go, find: "return -1" }] }
      - { id: TWICE, title: one rule twice, killed_by: ["result >= -1", "result >= -1"], edits: [{ file: calc/calc.go, find: "return -1" }] }
      - { id: BOTH, title: harmless and killed, harmless: true, killed_by: ["result >= -1"], edits: [{ file: calc/calc.go, find: "return -1" }] }
Y
proctor validate | grep PRF-01
