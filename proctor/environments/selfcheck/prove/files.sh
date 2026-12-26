#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project files
code <<'G'
func Same(a int) int { return a }
G
good='{ id: SAME, name: n, function: calc.Same, ensures: ["result == a"] }'
file() {
	echo "== $1"
	cat >proctor/proofs/rules.yaml
	prove | grep -E 'PRF-|INT-|RESULT|exit|PROVEN'
}
manifest() {
	echo "== $1"
	{
		printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n'
		cat
	} >proctor/manifest.yaml
	prove | grep -E 'PRF-|INT-|RESULT|exit|PROVEN|proctor prove'
}
printf 'proofs:\n  - %s\n' "$good" | file good
echo "== validate"
proctor validate | grep RESULT
printf 'proofs: []\n' | file no-proofs
printf 'proofs:\n' | file null-proofs
printf 'proofs:\n  - { id: SAME, name: n, function: calc.Same, ensures: ["true"], require: ["a > 0"] }\n' | file unknown-key
printf 'proofs:\n  - { id: SAME, id: SAME, name: n, function: calc.Same, ensures: ["true"] }\n' | file duplicate-key
printf 'proofs:\n  - { id: SAME, name: n, function: calc.Same }\n' | file no-ensures
printf 'proofs:\n  - { id: SAME, name: n, function: calc.Same, ensures: [] }\n' | file empty-ensures
printf 'proofs:\n  - { id: SAME, name: n, function: calc.Same, ensures: [" "] }\n' | file blank-rule
printf 'proofs:\n  - { id: SAME, name: n, function: calc.Same, requires: , ensures: ["true"] }\n' | file null-requires
printf 'proofs:\n  - { id: SAME, name: n, function: calc.Same, requires: [], ensures: ["true"] }\n' | file empty-requires
printf 'proofs:\n  - { id: SAME, name: n, function: calc.Same, ensures: [true] }\n' | file rule-not-text
printf 'proofs:\n  - { name: n, function: calc.Same, ensures: ["true"] }\n' | file no-id
printf 'proofs:\n  - { id: "a b", name: n, function: calc.Same, ensures: ["true"] }\n' | file bad-id
printf 'proofs:\n  - { id: SAME, function: calc.Same, ensures: ["true"] }\n' | file no-name
printf 'proofs:\n  - { id: SAME, name: n, ensures: ["true"] }\n' | file no-function
printf 'proofs:\n  - { id: SAME, name: n, function: Same, ensures: ["true"] }\n' | file no-folder
printf 'proofs:\n  - { id: SAME, name: n, function: ../calc.Same, ensures: ["true"] }\n' | file outside
printf 'proofs:\n  - %s\n  - %s\n' "$good" "$good" | file same-id
printf 'proofs:\n  - %s\n' "$good" >proctor/proofs/rules.yaml
printf '' | manifest none
mv proctor/proofs/rules.yaml "$tmp/rules.yaml"
printf 'proofs: []\n' | manifest empty-list
printf 'proofs:\n' | manifest null-list
printf 'proofs:\n  - { id: rules, path: proofs/gone.yaml }\n' | manifest gone
printf 'proofs:\n  - { id: rules, path: ../rules.yaml }\n' | manifest outside
printf 'proofs:\n  - { id: rules, path: specs/a.yaml }\n' | manifest a-specification
mv "$tmp/rules.yaml" proctor/proofs/rules.yaml
printf 'proofs:\n  - { id: rules, path: proofs/rules.yaml }\n  - { id: rules, path: proofs/rules.yaml }\n' | manifest listed-twice
rm -r proctor/proofs
printf '' | manifest without-files
proctor validate | grep RESULT
mkdir -p proofs/proctor/proofs
printf 'project: rules\nmanifest: manifest.yaml\n' >proofs/proctor/proctor.yaml
printf 'proofs:\n  - %s\n' "$good" >proofs/proctor/proofs/rules.yaml
apart() {
	echo "== $1"
	shift
	"$@" -c proofs/proctor/proctor.yaml >"$tmp/said" 2>&1
	code=$?
	grep -E '^Note: the manifest|INT-|PRF-|ENV-|RESULT|PROVEN' "$tmp/said" | grep -v 'has no requires'
	echo "exit $code"
}
printf 'proofs:\n  - { id: rules, path: proofs/rules.yaml }\n' >proofs/proctor/manifest.yaml
apart alone-prove proctor prove
apart alone-validate proctor validate
apart alone-run proctor run
apart alone-env proctor env up
printf 'discovery: discovery.yaml\n' >>proofs/proctor/proctor.yaml
printf 'campaigns: []\n' >proofs/proctor/discovery.yaml
apart alone-discover proctor discover
printf 'proofs: []\n' >proofs/proctor/manifest.yaml
apart nothing-prove proctor prove
apart nothing-validate proctor validate
printf 'specifications:\n  - { id: a, path: specs/a.yaml }\nproofs:\n  - { id: rules, path: proofs/rules.yaml }\n' >proofs/proctor/manifest.yaml
mkdir proofs/proctor/specs
cp proctor/specs/a.yaml proofs/proctor/specs/a.yaml
apart beside-prove proctor prove
rm -r proofs/proctor/specs proofs/proctor/discovery.yaml
printf 'proofs:\n  - { id: rules, path: proofs/rules.yaml }\n' >proofs/proctor/manifest.yaml
printf 'project: rules\nmanifest: manifest.yaml\nenvironment: { up: env/up.sh }\n' >proofs/proctor/proctor.yaml
apart half-environment proctor validate
