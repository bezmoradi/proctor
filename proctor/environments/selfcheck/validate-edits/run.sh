#!/bin/sh
set -u
kind=$1
file=$2
src=proctor/environments/selfcheck/validation-http
dir=$(mktemp -d) || exit 9
trap 'rm -rf "$dir"' EXIT
mkdir "$dir/proctor" && cp -R "$src/." "$dir/proctor/" || exit 9
find "$dir/proctor" -name 'discover-*' -exec rm -f {} + || exit 9
case $kind in
config) cp "$file" "$dir/proctor/proctor.yaml" || exit 9 ;;
spec) cp "$file" "$dir/proctor/specs/http.yaml" || exit 9 ;;
*)
	echo "run.sh: the kind is config or spec, not $kind" >&2
	exit 9
	;;
esac
proctor validate -r "$dir"
code=$?
case $code in
0 | 3 | 4) exit 0 ;;
esac
echo "run.sh: proctor validate exited $code, not 0 (passed), 3 (invalid) or 4 (integrity violation)" >&2
exit "$code"
