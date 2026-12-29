#!/bin/sh
set -u
d=$(mktemp -d) || exit 9
trap 'rm -rf "$d"' EXIT
mkdir "$d/repo" && cp -R proctor/environments/selfcheck/report-inputs/proctor "$d/repo/" && cd "$d/repo" && git init -q && git add -A &&
	git -c user.name=selfcheck -c user.email=selfcheck@example.invalid -c commit.gpgsign=false commit -qm fixture || exit 9
export INPUTS_TOKEN=token-value-0123456789ab INPUTS_LICENSE=license-value-0123456789
unset DOCKER_CONTEXT
case $1 in
rehearsal)
	set -- --authoritative --rehearse --base HEAD --instances 2 --ready-timeout 21s --start-timeout 90s --up-timeout 50s \
		--environment-var INPUTS_LICENSE --environment-var INPUTS_PASSWORD=password-value-012345678 --environment-var INPUTS_EMPTY=
	;;
local) set -- --instances 1 --down-timeout 55s ;;
*) exit 9 ;;
esac
proctor run --json --report "$d/report.json" "$@" >"$d/stdout" 2>"$d/stderr"
code=$?
cat "$d/stdout"
if grep -E 'token-value|license-value|password-value|api-selfcheck' "$d/report.json" "$d/stdout" "$d/stderr" >/dev/null; then
	echo "a variable's value is in the report or the output"
	exit 8
fi
cat "$d/stderr" >&2
exit "$code"
