#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo harmless
cat >proctor/proctor.yaml <<'Y'
project: harmless
manifest: manifest.yaml
mutation: { mutants: mutants.yaml }
environment: { up: env/up.sh, down: env/down.sh }
drivers: { cli: { official: cli, policy: { commands: { read: { program: sh, args: [answer.sh], file_args: [], kind: observe }, limit: { program: sh, args: [limit.sh], file_args: [], kind: observe } } } } }
Y
cat >proctor/env/up.sh <<U
#!/bin/sh
echo "\$PROCTOR_MUTANT" >>"$tmp/ups"
if [ "\$PROCTOR_MUTANT" = M-06 ] && ! mkdir "$tmp/started" 2>/dev/null; then exit 7; fi
printf 'environment: review\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
U
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: a word
    steps:
      - { id: read, do: cli.run, with: { command: read }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: hello } } }
  - id: A-3
    name: the limit
    steps:
      - { id: limit, do: cli.run, with: { command: limit }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.limit] }, save: { limit: $.stdout_json.limit } }
      - { id: over, do: cli.run, with: { command: limit }, expect: { equal: { $.exit_code: 0 }, at_least: { $.stdout_json.count: "${limit}" } } }
  - id: A-2
    name: the whole answer
    steps:
      - { id: read, do: cli.run, with: { command: read }, expect: { equal: { $.exit_code: 0, $.stdout_text: "hello\nbye\n" } } }
Y
echo bye >"$tmp/kept"
printf 'word() { echo hello; }\nkept() { cat "%s"; }\nword\nkept\n' "$tmp/kept" >answer.sh
echo 'echo "{ \"limit\": 3, \"count\": 5 }"' >limit.sh
cat >proctor/mutants.yaml <<Y
- { id: M-01, title: another way to write it, harmless: true, edits: [{ file: answer.sh, find: echo hello, replace: "printf 'hello\\\\n'" }] }
- { id: M-02, title: the lines change places, harmless: true, edits: [{ file: answer.sh, find: "word\nkept\n", replace: "kept\nword\n" }] }
- { id: M-03, title: a scenario fails once, harmless: true, edits: [{ file: answer.sh, find: "word\nkept\n", replace: "word\nmkdir '$tmp/once' 2>/dev/null || ! mkdir '$tmp/twice' 2>/dev/null && kept\n" }] }
- { id: M-04, title: a step ends in an error, harmless: true, edits: [{ file: limit.sh, find: ": 3", replace: ": true" }] }
- { id: M-05, title: a defect, killed_by: [{ scenario: A-2, step: read }], edits: [{ file: answer.sh, find: "word\nkept\n", replace: "word\n" }] }
- { id: M-06, title: the second copy doesn't start, harmless: true, edits: [{ file: answer.sh, find: "word\nkept\n", replace: "word\n" }] }
- { id: M-07, title: the edit breaks what every copy shares, harmless: true, edits: [{ file: answer.sh, find: "word\nkept\n", replace: "word\necho gone >'$tmp/kept'\n" }] }
Y
judge() {
	: >"$tmp/ups"
	proctor mutate --no-progress --report "$tmp/report.json" --mutants "$@" >"$tmp/shown" 2>&1
	code=$?
	echo "exit $code"
	sed -n -e 's/ in [0-9][^ ]*$//' -e '/^Baseline/p' -e '/^  M-0/,/^RESULT/p' "$tmp/shown" | sed -E -e 's/   \(([0-9]+m)?[0-9.]+(s|ms)\)$//' -e 's#[^ ]*/proctor-instances#TMP#g' -e 's/within [0-9.]+s/in time/'
	echo "copies:$(sed 's/^/ /' "$tmp/ups" | tr -d '\n')"
}
judge M-01,M-05 --killed-by-only
judge M-01,M-02,M-03,M-04,M-05
proctor mutants html "$tmp/report.json" --out "$tmp/html" >/dev/null || exit 9
awk '/<h2 id="alarms"/, /<\/section>/ { print } /<dt>Mutation score/ { print } /<caption>Mutants by/ { getline; print }' "$tmp/html/index.html" | sed -e 's/<[^>]*>/ /g' -e 's/  */ /g' -e 's/^ //' -e 's/ $//' | grep .
judge M-06
judge M-07
echo "== contradictions"
cat >proctor/mutants.yaml <<Y
- { id: M-01, title: both, harmless: true, killed_by: [A-1], edits: [{ file: answer.sh, find: echo hello, replace: echo bye }] }
Y
proctor validate | grep MUT-01
