#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project wraps-use
code <<'G'
func Average(a, b int) int { return a + (b-a)/2 }

func Doubled(n int) int {
	c := 0
	for i := 0; i < n; i++ {
		c += 2
	}
	return c
}

func Item(x []int8, i int) int8 { return x[i] + 1 }
G
rules <<'Y'
  - id: AVERAGE
    name: the defect the rule is for
    function: calc.Average
    requires: ["0 <= a", "a <= b"]
    ensures: ["noOverflow()", "a <= result && result <= b"]
    mutants:
      - { id: SUM, title: adds first, edits: [{ file: calc/calc.go, find: "a + (b-a)/2", replace: "(a + b) / 2" }], killed_by: ["noOverflow()"] }
      - { id: LOW, title: always the low end, edits: [{ file: calc/calc.go, find: "a + (b-a)/2", replace: "a" }], killed_by: ["noOverflow()"] }
  - { id: DOUBLED, name: a loop that runs too long, function: calc.Doubled, requires: ["n >= 0"], ensures: ["noOverflow()"], loops: [{ loop: "for i := 0; i < n; i++", keeps: ["c == 2 * i", "i <= n", "i >= 0"] }] }
  - { id: ITEM, name: a panic is found too, function: calc.Item, requires: ["len(x) == 1", "x[0] < 100"], ensures: ["noOverflow()"] }
Y
prove
prove --mutate
proctor prove --another-result AVERAGE 2>/dev/null | sed -n '/another result/,/^$/p'
proctor validate | grep -o 'proofs\.no_overflow' | sort -u
code <<'G'
func Same(noOverflowing int) int { return noOverflowing }
G
for rule in '(noOverflow())' 'noOverflowing == result'; do
	rules <<Y
  - { id: SAME, name: n, function: calc.Same, ensures: ["$rule"] }
Y
	echo "== $rule: $(proctor validate | grep -c 'proofs\.no_overflow')"
done
