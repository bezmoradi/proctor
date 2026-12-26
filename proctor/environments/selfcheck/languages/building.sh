#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
fixture=$(dirname "$fixture")/building.py
language building
cat >shop/price.py <<'P'
def below(prices, limit):
    kept = []
    for price in prices:
        if price < limit:
            kept.append(price)
    return kept
P
proof() {
	printf '  - { id: %s, name: n, function: "python:shop/price.py:%s", requires: ["prices != nil"], ensures: ["%s"], loops: [{ loop: "for price in prices", keeps: ["%s"] }] }\n' "$@"
}
lower='every(k, 0, len(result), result[k] < limit)'
kept='every(k, 0, len(kept), kept[k] < limit)'
{
	echo 'proofs:'
	proof BELOW below "$lower" "$kept"
	proof TIGHT tight "$lower" "$kept"
	proof WHOLE below 'len(result) == len(prices)' "$kept"
	proof SHORT short 'len(result) <= 2' 'len(kept) <= 2'
	proof LIMITED limited 'len(result) <= 1000' 'len(kept) <= 1000'
	proof LARGE large 'len(result) <= 1000' 'len(kept) <= 1000'
	proof CLAIMED claimed 'len(result) <= 1000' 'len(kept) <= 1000'
	proof AFAR afar "$lower" "$kept"
	proof NEGATIVE negative "$lower" "$kept"
} >proctor/proofs/rules.yaml
prove
