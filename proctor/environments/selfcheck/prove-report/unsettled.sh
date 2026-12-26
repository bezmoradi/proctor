#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove-report/lib.sh
project unsettled
code <<'G'
func Same(a int8) int8 { return a }
G
rules <<'Y'
  - { id: SAME, name: n, function: calc.Same, ensures: ["result == a"] }
  - { id: MORE, name: n, function: calc.Same, ensures: ["result >= a"] }
Y
printf 'specifications:\n  - { id: a, path: specs/a.yaml }\nproofs:\n  - { id: rules, path: proofs/rules.yaml }\n  - { id: more, path: proofs/more.yaml }\n' >proctor/manifest.yaml
printf 'proofs:\n  - { id: LAST, name: n, function: calc.Same, ensures: ["result <= a"] }\n' >proctor/proofs/more.yaml
out=$tmp/out.json
judged() {
	echo "== $1"
	proctor run --no-progress --report "$out" >/dev/null 2>&1
	echo "run exit $?"
	grep '"unsettled_proof_files"' "$out"
	verdict "$out"
}
verdict() {
	proctor report verdict "$1" --mode local --allow-unproven sandbox | sed -e "s#$tmp#TMP#g" -e 's/, Proctor [^,]*, commit [0-9a-f]*/, Proctor V, commit C/'
}
changed() {
	echo "== $1"
	sed "s/\"unsettled_proof_files\": 0/$2/" "$out" >"$tmp/edited.json"
	verdict "$tmp/edited.json"
}
noted() {
	echo "== $1"
	shift
	"$@" >"$tmp/said" 2>&1
	code=$?
	grep '^Note: .*proof' "$tmp/said"
	echo "exit $code"
}
commit several
judged two
noted validate proctor validate
noted validate-commit proctor validate --commit HEAD
echo "== as JSON"
proctor validate --commit HEAD --json | grep -c '^    "proctor/manifest.yaml lists 2 proof files'
printf 'specifications:\n  - { id: a, path: specs/a.yaml }\nproofs:\n  - { id: rules, path: proofs/rules.yaml }\n' >proctor/manifest.yaml
rm proctor/proofs/more.yaml
commit one
judged one
printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n' >proctor/manifest.yaml
rm -r proctor/proofs
commit none
judged none
noted validate-commit-without proctor validate --commit HEAD
changed missing '"other": 0'
changed text '"unsettled_proof_files": "0"'
changed negative '"unsettled_proof_files": -1'
changed fraction '"unsettled_proof_files": 0.5'
