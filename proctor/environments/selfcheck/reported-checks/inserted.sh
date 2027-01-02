#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo inserted
printf 'project: inserted\nmanifest: manifest.yaml\nenvironment: { up: env/up.sh, down: env/down.sh }\ndrivers: { app: { official: http } }\nidentities: { anonymous: { type: none } }\n' >proctor/proctor.yaml

now() {
	echo 'scenarios:' >proctor/specs/a.yaml
	while read -r id expect; do
		printf '  - id: %s\n    name: %s\n    steps:\n      - { id: get, do: app.request, identity: anonymous, with: { method: GET, path: /x }, expect: { %s } }\n' "$id" "$id" "$expect" >>proctor/specs/a.yaml
	done
}

now <<'Y'
FIRST equal: { "$.i[0].n": a, "$.i[1].n": b }
PRESENT equal: { "$.i[1].n": b }, present: ["$.i[1].id"]
REPEATED equal: { "$.i[2].r": u, "$.i[4].r": u }
TEXT equal: { "$.i[1].r": u }, contains: { "$.i[1].t": foo }
TWO equal: { "$.i[0].n": a, "$.i[1].n": b, "$.i[2].n": c }
NESTED equal: { "$.g[1].i[0].n": a, "$.g[1].i[3].n": b }
LOST equal: { "$.i[1].n": b, "$.i[2].n": c }
WEAKER equal: { "$.i[1].n": b }, at_least: { "$.i[1].q": 5 }
ALONE contains: { "$.i[0].t": refused }
BEFORE equal: { "$.i[2].n": b }, present: ["$.i[2].id"]
SWAPPED present: ["$.i[0].id", "$.i[1].name"]
LONGER equal: { "$.i[1].n": b }, absent: ["$.i[2]"]
ONLY present: ["$.i[0].id", "$.i[1].id"]
LOOSER at_least: { "$.s[0].n": 5, "$.s[1].n": 5 }
EQUALS equal: { "$.s[0].ok": true, "$.s[1].ok": true, "$.s[2].ok": true }
TOLD at_least: { "$.s[0].n": 5, "$.s[1].n": 5 }, equal: { "$.s[1].t": b }
LESS contains: { "$.s[0].n": "id=7", "$.s[1].n": "id=7" }, equal: { "$.s[1].t": b }
WIDER matches: { "$.s[0].n": "a+", "$.s[2].n": "a+" }, equal: { "$.s[2].t": b }
DROPPED excludes: { "$.s[0].n": [foo, bar], "$.s[1].n": [foo, bar] }, equal: { "$.s[1].t": b }
LONGTEXT excludes: { "$.s[0].n": err, "$.s[1].n": err }, equal: { "$.s[1].t": b }
FEWER any: { "$.s[0].l": { a: 1, b: 2 }, "$.s[1].l": { a: 1, b: 2 } }, equal: { "$.s[1].t": b }
OTHER matches: { "$.s[0].n": "a+", "$.s[1].n": "b+" }, equal: { "$.s[1].t": b }
Y
commit base
now <<'Y'
FIRST equal: { "$.i[0].n": new, "$.i[1].n": a, "$.i[2].n": b }
PRESENT equal: { "$.i[2].n": b }, present: ["$.i[2].id"]
REPEATED equal: { "$.i[3].r": u, "$.i[5].r": u }
TEXT equal: { "$.i[1].r": x, "$.i[2].r": u }, contains: { "$.i[1].t": new, "$.i[2].t": foo }
TWO equal: { "$.i[0].n": a, "$.i[1].n": x, "$.i[2].n": b, "$.i[3].n": y, "$.i[4].n": c }
NESTED equal: { "$.g[2].i[0].n": a, "$.g[2].i[3].n": b }
LOST equal: { "$.i[2].n": b }
WEAKER equal: { "$.i[2].n": b }, at_least: { "$.i[1].q": 1, "$.i[2].q": 4 }
ALONE contains: { "$.i[0].t": e, "$.i[1].t": refused }
BEFORE equal: { "$.i[1].n": b }, present: ["$.i[1].id"]
SWAPPED present: ["$.i[1].id", "$.i[0].name"]
LONGER equal: { "$.i[2].n": b }, absent: ["$.i[3]"]
ONLY present: ["$.i[1].id", "$.i[2].id"]
LOOSER at_least: { "$.s[0].n": 1, "$.s[1].n": 5, "$.s[2].n": 5 }
EQUALS equal: { "$.s[2].ok": true, "$.s[3].ok": true, "$.s[4].ok": true }
TOLD at_least: { "$.s[0].n": 1, "$.s[1].n": 5, "$.s[2].n": 5 }, equal: { "$.s[2].t": b }
LESS contains: { "$.s[0].n": "id=", "$.s[1].n": "id=7", "$.s[2].n": "id=7" }, equal: { "$.s[2].t": b }
WIDER matches: { "$.s[0].n": ".+", "$.s[1].n": "a+", "$.s[3].n": "a+" }, equal: { "$.s[3].t": b }
DROPPED excludes: { "$.s[0].n": [foo], "$.s[1].n": [foo, bar], "$.s[2].n": [foo, bar] }, equal: { "$.s[2].t": b }
LONGTEXT excludes: { "$.s[0].n": "err: fatal", "$.s[1].n": err, "$.s[2].n": err }, equal: { "$.s[2].t": b }
FEWER any: { "$.s[0].l": { a: 1 }, "$.s[1].l": { a: 1, b: 2 }, "$.s[2].l": { a: 1, b: 2 } }, equal: { "$.s[2].t": b }
OTHER matches: { "$.s[0].n": "c+", "$.s[1].n": "a+", "$.s[2].n": "b+" }, equal: { "$.s[2].t": b }
Y
proctor diff --base HEAD --working-tree | grep -E '^  (assertion_|[A-Z]+ get )'
