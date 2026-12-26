#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove-report/lib.sh
project files
code <<'G'
func Same(a int8) int8 { return a }
G
rules <<'Y'
  - { id: SAME, name: n, function: calc.Same, ensures: ["result == a"] }
Y
commit same
out=$tmp/out.json
written() {
	if [ -f "$1" ]; then
		echo "written: $(grep -E '^  "(result|exit_code|mode|command)"|"verdict"|worktree_dirty' "$1" | tr -d ' \n') $(find "$1" -perm 600 | grep -c .)"
	else
		echo "no report"
	fi
}
try() {
	echo "== $1"
	shift
	prove "$@" | sed 's#/[.]proctor-[0-9]*:#/.proctor-N:#'
}
try report --report "$out"
written "$out"
prove >"$tmp/plain"
prove --report "$out" | cmp - "$tmp/plain" && echo "the text is the same as without --report"
proctor prove --json --report "$out" >"$tmp/printed"
cmp "$tmp/printed" "$out" && echo "the file holds what --json prints"
rm "$out"
echo "== edited"
echo '// changed' >>calc/calc.go
proctor prove --report "$out" >/dev/null
written "$out"
git checkout -q calc/calc.go
rm "$out"
try unknown-flag --report "$out" --nope
written "$out"
rm "$out"
try protected --report proctor/report.json
written proctor/report.json
mkdir "$tmp/folder"
try folder --report "$tmp/folder"
ln -s "$tmp/gone.json" "$tmp/link.json"
try link --report "$tmp/link.json"
written "$tmp/gone.json"
try no-folder --report "$tmp/missing/out.json"
echo "== refused as JSON"
proctor prove --json --report proctor/report.json >"$tmp/said" 2>/dev/null
echo "exit $?"
grep -E '"(result|exit_code)"|protected' "$tmp/said"
mkdir "$tmp/taken"
go_wrapper <<'S'
[ ! -d "$tmp/taken" ] || rmdir "$tmp/taken"
exec "$real" "$@"
S
try taken-away --report "$tmp/taken/out.json"
mkdir "$tmp/taken"
echo "== taken away as JSON"
proctor prove --json --report "$tmp/taken/out.json" 2>/dev/null >"$tmp/said"
echo "exit $?"
grep -E '^  "(result|exit_code)"|writing the report|"verdict"' "$tmp/said" | sed "s#$tmp#TMP#g; s#/[.]proctor-[0-9]*:#/.proctor-N:#"
