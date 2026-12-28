#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project notes
code <<'G'
import "errors"

func Charge(spent, limit, amount int64) int64 {
	if amount <= 0 || amount > limit-spent {
		return spent
	}
	return spent + amount
}

func Half(n uint8) (half uint8, err error) {
	if n > 100 {
		return 0, errors.New("too large")
	}
	return n / 2, nil
}

func Find(x []int, t int) int {
	for i, v := range x {
		if v == t {
			return i
		}
	}
	return -1
}

func Keep(x []int) []int { return x }
G
rules <<'Y'
  - { id: ANY-1, name: true for any result, function: calc.Charge, requires: ["0 <= spent && spent <= limit"], ensures: ["true"] }
  - { id: ANY-2, name: the result is itself, function: calc.Charge, requires: ["0 <= spent && spent <= limit"], ensures: ["result == result", "result <= limit"] }
  - { id: ANY-3, name: a byte is never negative, function: calc.Half, ensures: ["half >= 0"] }
  - { id: ANY-4, name: only the parameters matter, function: calc.Half, requires: ["n <= 9"], ensures: ["n < 10 || half == 7"] }
  - { id: ANY-5, name: every list has a length, function: calc.Keep, ensures: ["len(result) >= 0"] }
  - { id: PART-1, name: seven may pass the limit, function: calc.Charge, requires: ["0 <= spent && spent <= limit"], ensures: ["result <= limit || result == 7"] }
  - { id: PART-2, name: one part of three lets more pass, function: calc.Charge, requires: ["0 <= spent && spent <= limit"], ensures: ["result >= spent && (result == limit || result == limit + 1 || result < limit)"] }
  - { id: PART-3, name: an index beyond the list, function: calc.Find, requires: ["len(x) <= 3"], ensures: ["result < len(x) || result == 9"] }
  - { id: PART-4, name: an index beyond a list of any length, function: calc.Find, ensures: ["result < len(x) || result == len(x)"] }
  - { id: FAIR-1, name: a charge that is refused changes nothing, function: calc.Charge, requires: ["0 <= spent && spent <= limit"], ensures: ["result <= limit", "amount > 0 || result == spent", "result == spent || result == spent + amount"] }
  - { id: FAIR-2, name: half of a number that isn't refused, function: calc.Half, ensures: ["err != nil || half <= 50", "(err == nil) == (n <= 100)"] }
  - { id: FAIR-3, name: a search finds the item, function: calc.Find, requires: ["len(x) <= 3"], ensures: ["result == -1 || 0 <= result && result < len(x) && x[result] == t", "result != -1 || every(i, 0, len(x), x[i] != t)"] }
  - { id: FAIR-4, name: a search in a list of any length, function: calc.Find, ensures: ["result == -1 || result < len(x) && x[result] == t"] }
  - { id: WRONG, name: a broken proof gets no note, function: calc.Half, ensures: ["true", "half <= 9"] }
Y
prove
rules <<'Y'
  - { id: ANY, name: the note in the report, function: calc.Charge, requires: ["0 <= spent && spent <= limit"], ensures: ["true"] }
  - { id: FAIR, name: no note, function: calc.Charge, requires: ["0 <= spent && spent <= limit"], ensures: ["result <= limit"] }
Y
proctor prove --json | python3 -c 'import json, sys
report = json.load(sys.stdin)
print(report["exit_code"])
for proof in report["proofs"]:
    print(proof["id"], proof["verdict"], proof.get("notes"))'
