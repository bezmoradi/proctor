#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language sides
cat >shop/price.py <<'P'
def given(a, b, c, d, e, f, g, h, limit, other):
    return limit


def paired(a, b, c, d, e, f, g, h, limit, other):
    return other if a == b and c == d and e == f and g == h else limit


def item(start, length, room, there, at, other, prices):
    if at < 0 or at >= length:
        raise IndexError
    return prices[start + at]


def lowest():
    return 8 >> 0


branched = chosen = simple = turned = given
chosenitem = item
P
number() { printf '{"op": "const", "type": "int32", "number": "%s"}' "$1"; }
wide() { printf '{"op": "const", "type": "int64", "number": "%s"}' "$1"; }
name() { printf '{"op": "var", "name": "%s"}' "$1"; }
both() { printf '{"op": "and", "args": [%s, %s]}' "$1" "$2"; }
same() { printf '{"op": "eq", "args": [%s, %s]}' "$(name "$1")" "$(name "$2")"; }
rare=$(both "$(both "$(same a b)" "$(same c d)")" "$(both "$(same e f)" "$(same g h)")")
returned() { printf '{"kind": "return", %s, "values": [%s]}' "$(at "$1")" "$2"; }
any() { printf '{"kind": "any", %s, "targets": [{"name": "one", "type": "int64"}], "values": [%s, %s]}' "$(at "$1")" "$(wide "$2")" "$(wide "$3")"; }
when() { printf '{"kind": "branch", %s, "condition": %s, "then": [%s]}' "$(at "$1")" "$2" "$3"; }
priced() {
	params=
	for p in a b c d e f g h limit other; do params="$params, {\"name\": \"$p\", \"type\": \"int32\"}"; done
	printf '{"assumes": "all fit 32 bits", "params": [%s], "results": [{"name": "result", "type": "int32"}], "steps": [%s]}' "${params#, }" "$1"
}
choice() { returned "$1" "{\"op\": \"choose\", \"args\": [$rare, $(name other), $(name limit)]}"; }
rarely=$(when 2 "$rare" "$(returned 2 "$(name other)")")
loop='{"kind": "call", '$(at 10)', "targets": [], "body": [{"kind": "assign", '$(at 10)', "targets": [{"name": "left", "type": "int32"}], "values": ['$(name limit)']}, {"kind": "loop", '$(at 11)', "condition": {"op": "lt", "args": ['$(number 0)', '$(name left)']},
 "body": [{"kind": "assign", '$(at 12)', "targets": [{"name": "left", "type": "int32"}], "values": [{"op": "sub", "args": ['$(name left)', '$(number 1)']}]}],
 "loop": {"line": "while left > 0:", "called": "turns", "left": '$(name left)', "variables": [{"name": "left", "type": "int32"}]}}, {"kind": "return", '$(at 13)', "values": []}]}'
priced "$(any 2 1 1), $rarely, $(returned 2 "$(name limit)")" | translated branched
priced "$(any 2 1 1), $(choice 2)" | translated chosen
priced "$(choice 2)" | translated simple
priced "$(any 6 1 1), $(choice 6)" | translated paired
priced "$loop, $rarely, $(returned 13 "$(name limit)")" | translated turned
long() {
	translated "$1" <<J
{"assumes": "a list is shorter than 2^40",
 "params": [{"name": "start", "type": "int64"}, {"name": "length", "type": "int64"}, {"name": "room", "type": "int64"}, {"name": "there", "type": "bool"}, {"name": "at", "type": "int64"}, {"name": "other", "type": "int64"}],
 "results": [{"name": "result", "type": "int64"}], "memories": [{"name": "m", "type": "int64[]"}], "free": "free",
 "given": [{"name": "prices", "start": "start", "length": "length", "capacity": "room", "set": "there", "most": 1099511627776, "items": [{"memory": "m"}]}],
 "steps": [$2]}
J
}
price='{"op": "item", "args": ['$(name m)', {"op": "add", "args": ['$(name start)', '$(name at)']}]}'
many='{"op": "lt", "args": ['$(wide 1000)', '$(name length)']}'
outside='{"op": "or", "args": [{"op": "lt", "args": ['$(name at)', '$(wide 0)']}, {"op": "le", "args": ['$(name length)', '$(name at)']}]}'
long item "$(when 16 "$outside" "{\"kind\": \"panic\", $(at 16), \"what\": \"outside\"}"), $(when 17 "$many" "$(returned 17 "$(name other)")"), $(returned 17 "$price")"
long chosenitem "$(when 16 "$outside" "{\"kind\": \"panic\", $(at 16), \"what\": \"outside\"}"), $(returned 17 "{\"op\": \"choose\", \"args\": [$many, $(name other), $price]}")"
shifted='{"op": "shr", "args": ['$(wide 8)', {"op": "add", "args": ['$(name one)', '$(wide 128)']}]}'
translated lowest <<J
{"assumes": "nothing", "results": [{"name": "result", "type": "int64"}], "steps": [$(any 21 -128 127), $(returned 21 "$shifted")]}
J
cat >proctor/proofs/rules.yaml <<'R'
proofs:
  - { id: BRANCH-1, name: a rare branch gives the other number, function: "python:shop/price.py:branched", ensures: ["!(a == b && c == d && e == f && g == h) || result == other"] }
  - { id: BRANCH-2, name: a branch for a long list gives the other number, function: "python:shop/price.py:item", requires: ["at >= 0", "at < len(prices)"], ensures: ["len(prices) <= 1000 || result == other"] }
  - { id: LOOP-1, name: a rare branch after a loop gives the other number, function: "python:shop/price.py:turned", ensures: ["!(a == b && c == d && e == f && g == h) || result == other"] }
  - { id: CHOOSE-1, name: a rare choice gives the other number, function: "python:shop/price.py:chosen", ensures: ["!(a == b && c == d && e == f && g == h) || result == other"] }
  - { id: CHOOSE-2, name: a choice for a long list gives the other number, function: "python:shop/price.py:chosenitem", requires: ["at >= 0", "at < len(prices)"], ensures: ["len(prices) <= 1000 || result == other"] }
  - { id: CHOOSE-3, name: the same in a function without a step that needs following, function: "python:shop/price.py:simple", ensures: ["!(a == b && c == d && e == f && g == h) || result == other"] }
  - { id: CHOOSE-4, name: the function chooses the same, function: "python:shop/price.py:paired", ensures: ["!(a == b && c == d && e == f && g == h) || result == other"] }
  - { id: ANY-1, name: any number from a negative one, function: "python:shop/price.py:lowest", ensures: ["result >= 0"] }
R
prove
