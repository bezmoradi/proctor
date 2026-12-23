#!/bin/sh
set -u
d=$(mktemp -d) || exit 9
trap 'rm -rf "$d"' EXIT
mkdir "$d/repo" && cp -R proctor/environments/selfcheck/report-inputs/proctor "$d/repo/" && cd "$d/repo" && git init -q && git add -A &&
	git -c user.name=selfcheck -c user.email=selfcheck@example.invalid -c commit.gpgsign=false commit -qm fixture || exit 9
export INPUTS_TOKEN=TOKEN_VALUE_ONE
try() {
	text=$1
	shift
	proctor run --no-progress --report "$d/report.json" "$@" >"$d/stdout" 2>"$d/stderr"
	echo "  exit $?, shown in: $(cd "$d" && grep -lF "$text" report.json stdout stderr | tr '\n' ' ')"
	grep -hoE 'binding: drivers\.cli\.TOKEN_env: [^"]*|"(name|binding_key)": "[^"]*(TOKEN_env|MISSING|VALUE_[A-Z]+)"' "$d/report.json" | LC_ALL=C sort -u | sed 's/^/  /'
}
for text in INPUTS_MISSING PASSWORD_VALUE_TWO TOKEN_VALUE_ONE supersecret0123456789 JBSWY3DPEHPK3PXP; do
	echo "$text, rehearsal"
	try "$text" --authoritative --rehearse --base HEAD --environment-var INPUTS_PASSWORD=PASSWORD_VALUE_TWO --environment-var "INPUTS_NAME=$text"
	echo "$text, local"
	INPUTS_PASSWORD=PASSWORD_VALUE_TWO INPUTS_NAME=$text try "$text"
done
