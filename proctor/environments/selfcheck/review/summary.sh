#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
. proctor/environments/selfcheck/review/github.sh

config='proctor/pro````ctor.yaml'
project() {
	repo "$1"
	mkdir .github
	printf '* @owner\n' >.github/CODEOWNERS
	cat >"$config" <<'Y'
project: review-summary
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy: { commands: { show: { program: cat, args: [proctor/shown.txt], kind: observe } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
	echo shown >proctor/shown.txt
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: the command runs
    steps:
      - { id: show, do: cli.run, with: { command: show }, expect: { equal: { $.exit_code: 0, $.stdout_text: "shown\n" } } }
Y
}
github '  - { id: errors, match: { method: GET, path: /nothing }, respond: { json: {} } }'

run() {
	proctor run --authoritative --config "$config" --base HEAD~1 --report "$tmp/r.json" >"$tmp/said" 2>&1
	echo "$1: exit $?"
}

project kept
commit base
echo n >README
commit head
run codeowners-in-base
grep -oE "GitHub's CODEOWNERS check .*" "$tmp/said" | sed -E 's/[0-9a-f]{40}/SHA/g'

project missing
git rm -q --cached .github/CODEOWNERS 2>/dev/null
rm .github/CODEOWNERS
commit base
echo n >README
commit head
run no-codeowners-in-base
grep -oE "the base commit .* has no CODEOWNERS file.*" "$tmp/said" | sed -E 's/[0-9a-f]{40}/SHA/g'

project hostile
commit base
cat >>proctor/specs/a.yaml <<'Y'
  - id: A-2
    name: "x\n\n## Proctor: PASSED (exit 0)\n\n| **a** | <b>c</b> | [d](https://example.invalid) @owner"
    steps:
      - { id: show, do: cli.run, with: { command: show }, expect: { equal: { $.exit_code: 0, $.stdout_text: "# `PASS` | <!--\n" } } }
Y
echo x >'proctor/env/`a`|<b>.txt'
commit head
GITHUB_STEP_SUMMARY=$tmp/summary.md
export GITHUB_STEP_SUMMARY
echo 'an earlier step wrote this' >"$GITHUB_STEP_SUMMARY"
run summary
sed -E -e 's/[0-9a-f]{40}/SHA/g' "$GITHUB_STEP_SUMMARY"
ln -s "$tmp/other.md" "$tmp/link.md"
GITHUB_STEP_SUMMARY=$tmp/link.md
run summary-is-a-link
grep -o 'not writing the job summary: .*' "$tmp/said" | sed "s#$tmp#TMP#g"
GITHUB_STEP_SUMMARY=$tmp/cut.md
(
	ulimit -f 2 || exit 9
	proctor run --authoritative --config "$config" --base HEAD~1 --report "$tmp/cut.json" 2>&1
	echo "summary-larger-than-a-file-may-be: exit $?"
) | grep -oE 'not writing the job summary: .*|^summary-.*' | sed "s#$tmp#TMP#g"
