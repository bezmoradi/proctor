#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
shapes=$here/proctor/environments/selfcheck/verdict-shapes
cd "$tmp" || exit 9
unset GITHUB_SHA GITHUB_RUN_ID GITHUB_RUN_ATTEMPT

verdict() {
	label=$1
	edit=$2
	want=$3
	shift 3
	sed "$edit" "$shapes/authoritative.json" >edited.json
	say "verdict-$label" "$want" proctor report verdict edited.json "$@"
}

verdict accepted '' 'ACCEPTED'
verdict no-identity 's/"workflow_identity"/"identity"/' 'has no verified workflow identity'
verdict skipped-identity 's/"workflow_identity": {/"workflow_identity": "skipped", "was": {/' 'has no verified workflow identity'
verdict other-sha '/"workflow_identity"/,/}/s/"sha": "0/"sha": "f/' 'the workflow identity is for commit [^,;]*'
verdict other-run '/"workflow_identity"/,/}/s/"42"/"43"/' 'the workflow identity is for run [^,;]*'
verdict other-attempt '/"workflow_identity"/,/}/s/"1"/"2"/' 'the workflow identity is for run [^,;]*'
verdict commit-other '' 'the report tested commit [^;]*' --commit ffffffffffffffffffffffffffffffffffffffff
export GITHUB_SHA=0123456789abcdef0123456789abcdef01234567 GITHUB_RUN_ID=42 GITHUB_RUN_ATTEMPT=1
verdict github '' 'ACCEPTED' --github
GITHUB_RUN_ATTEMPT=2 verdict github-attempt '' 'the report comes from run [^;]*' --github
GITHUB_RUN_ID=41 verdict github-run '' 'the report comes from run [^;]*' --github
unset GITHUB_SHA GITHUB_RUN_ID GITHUB_RUN_ATTEMPT
proof='s/{ "name": "app" }/{ "name": "app", "proofs": [{ "name": "sandbox", "status": "STATUS", "detail": "d" }] }/'
verdict proof-failed "$(echo "$proof" | sed s/STATUS/failed/)" 'a failed proof is never allowed' --allow-unproven sandbox
verdict proof-allowed "$(echo "$proof" | sed s/STATUS/unproven/)" 'ACCEPTED' --allow-unproven app/sandbox
verdict proof-other-driver "$(echo "$proof" | sed s/STATUS/unproven/)" '[^;]*sandbox[^;]*' --allow-unproven db/sandbox
verdict proof-missing "$(echo "$proof" | sed s/STATUS/proven/)" 'no driver reports the proof[^;]*' --proof job_container
verdict proof-held "$(echo "$proof" | sed s/STATUS/proven/)" 'ACCEPTED' --proof sandbox
verdict proof-both "$(echo "$proof" | sed s/STATUS/proven/)" 'name the same proof' --proof sandbox --allow-unproven sandbox
verdict unowned 's/"unowned_protected_changes": \[\]/"unowned_protected_changes": [".github\/x"]/' '\.github/x' 
verdict unowned-missing 's/"unowned_protected_changes"/"unowned"/' "the report doesn't list the changed protected files"
verdict protected-changes '' 'protected changes?[^;]*' --protected-changes 1
verdict version-series '' 'written by[^;]*|0\.10\.0[^;]*' --proctor-version 0.10
verdict version-v '' 'ACCEPTED' --proctor-version v0.10.0
verdict aborted 's/"exit_code": 0,/"exit_code": 0, "aborted": true,/' 'the run was aborted'
verdict no-scenarios '/"scenarios": \[/,/^ \],/c\
 "scenarios": [],
s/"passed": 1,/"passed": 0,/
s/^  "scenarios": 1,/  "scenarios": 0,/' '[^;:]*(no|0) scenarios?[^;]*'
verdict no-drivers 's/"drivers": \[.*\],/"drivers": [],/' '[^;:]*drivers?[^;]*'
verdict errors 's/"errors": \[\],/"errors": ["disk full"],/' '[^;:]*errors[^;]*'
verdict errors-null 's/"errors": \[\],/"errors": null,/' '[^;:]*errors[^;]*'
verdict needs-none '' '[^;:]*needs[^;]*' --needs '{}'
GITHUB_ACTIONS=true verdict annotation 's/"exit_code": 0,/"exit_code": 0, "aborted": true,/' '^::error title=Proctor verdict::the run was aborted'
GITHUB_ACTIONS=true verdict annotation-cancelled '' '^::error title=Proctor verdict::[^;]*cancelled' --needs '{"verify":{"result":"cancelled"}}'
cp "$shapes/authoritative.json" whole.json
ln -s whole.json link.json
say verdict-link 'is a symbolic link, not a regular file' proctor report verdict link.json
cat whole.json whole.json >twice.json
say verdict-twice 'holds more than one JSON value' proctor report verdict twice.json

repo cut
cat >proctor/proctor.yaml <<'Y'
project: review-cut
manifest: manifest.yaml
secrets: [key]
redaction: { json_paths: [$.stdout_json.pin, "$.stdout_json.list[*].v"], headers: [x-vendor] }
drivers:
  cli:
    official: cli
    policy:
      commands:
        long: { program: sh, args: [-c, 'printf "%1010s token=%s\n" "" "$K"'], kind: observe, env: [K] }
        fields: { program: cat, args: [proctor/env/fields.json], kind: observe }
        later: { program: echo, args: [later PINVALUE-7788 LISTVAL-1234 VENDORVAL-99], kind: observe }
        unused: { program: echo, args: [UNUSEDSECRETVALUE0123456789], kind: observe }
environment: { up: env/up.sh, down: env/down.sh }
Y
printf '{"pin":"PINVALUE-7788","list":[{"v":"LISTVAL-1234"}],"headers":{"X-Vendor":"VENDORVAL-99"}}\n' >proctor/env/fields.json
cat >proctor/env/up.sh <<'S'
#!/bin/sh
printf 'environment: review\nsecrets: { key: { env: UNUSED } }\ndrivers: { cli: { K_env: LONG } }\n' >"$PROCTOR_INSTANCE_DIR/binding.yaml"
S
export LONG=SUPERSECRETVALUE0123456789 UNUSED=UNUSEDSECRETVALUE0123456789
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: C-1
    name: a secret at the driver's cut
    steps: [{ id: s, do: cli.run, with: { command: long }, expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: " +token=[A-Z0-9]+\n" } } }]
  - id: C-2
    name: fields the configuration redacts
    steps: [{ id: s, do: cli.run, with: { command: fields }, expect: { equal: { $.exit_code: 0, $.stdout_json.pin: "no", "$.stdout_json.list[0].v": "no", $.stdout_json.headers.X-Vendor: "no" } } }]
  - id: C-3
    name: the same values later
    steps: [{ id: s, do: cli.run, with: { command: later }, expect: { equal: { $.exit_code: 0, $.stdout_text: "no" } } }]
  - id: C-4
    name: a declared secret no step uses
    steps: [{ id: s, do: cli.run, with: { command: unused }, expect: { equal: { $.exit_code: 0, $.stdout_text: "no" } } }]
Y
lines=9 say hidden '^(PASS|FAIL|ERROR|INVALID) +C-[0-9]|RESULT: [A-Z]+' proctor run --no-progress --report "$tmp/cut.json"
for v in SUPERS PINVALUE LISTVAL VENDORVAL UNUSEDSECRET; do
	echo "$v in the report: $(grep -c "$v" "$tmp/cut.json"), in the terminal output: $(grep -c "$v" "$tmp/said")"
done
echo "redacted excerpt: $(grep -o 'token=\[redacted\]\\nstderr' "$tmp/cut.json" | head -n 1)"

repo numbers
cat >proctor/proctor.yaml <<'Y'
project: review-numbers
manifest: manifest.yaml
app_logs: { flush_wait: 50ms }
drivers:
  cli:
    official: cli
    policy:
      commands:
        big: { program: echo, args: ['{"id":9007199254740993}'], kind: observe }
        log: { program: sh, args: [-c, 'printf "%s\n" "$1" >>"${instance.dir}/app.log"', log], kind: act, targets: [log], extra_args: 1 }
        last: { program: sh, args: [-c, 'tail -n 1 "${instance.dir}/app.log"'], kind: observe, targets: [log] }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/env/up.sh <<'S'
#!/bin/sh
: >"$PROCTOR_INSTANCE_DIR/app.log"
printf 'environment: review\napp_logs: { file: "%s/app.log" }\n' "$PROCTOR_INSTANCE_DIR" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
S
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: N-1
    name: a number no float64 holds
    steps: [{ id: s, do: cli.run, with: { command: big }, expect: { equal: { $.exit_code: 0, $.stdout_json.id: 9007199254740992 } } }]
tables:
  - id: N-2
    name: a table whose setup logs an error
    setup:
      - { id: log, do: cli.run, with: { command: log, args: ['{"level":"ERROR","msg":"boom ${run.id} setup"}'] }, expect: { equal: { $.exit_code: 0 } } }
    do: cli.run
    with: { command: last }
    expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: "${run.id}${row.t}" } }
    columns: [case, t]
    rows: [[N-3, " set"], [N-4, " setup"]]
Y
say numbers 'RESULT: [A-Z]+' proctor run --no-progress --report "$tmp/numbers.json"
say show-number 'expected [0-9]+, got [0-9]+' proctor report show N-1 "$tmp/numbers.json"
lines=3 say show-table 'table N-2  a table[^(]*|unexpected ERROR "boom' proctor report show N-2 "$tmp/numbers.json"
say show-table-json '"unexpected"' proctor report show --json N-2 "$tmp/numbers.json"
echo '{"scenarios":[]} {}' >"$tmp/two.json"
say show-two 'it holds more than one JSON value' proctor report show N-1 "$tmp/two.json"

repo html
cat >proctor/proctor.yaml <<'Y'
project: review-html
manifest: manifest.yaml
mutation: { mutants: mutants.yaml }
drivers:
  cli:
    official: cli
    policy:
      commands:
        a: { program: grep, args: [-c, 'return "b"', a.go], kind: act, targets: [a] }
        show: { program: echo, args: [ok], kind: observe, targets: [a] }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >a.go <<'G'
package a

func F(x int) string {
	if x > 1 { // <script>
		return "a"
	}
	return "b"
}
G
cat >proctor/mutants.yaml <<'Y'
- id: M-1
  title: caught <b>one</b>
  edits: [{ file: a.go, find: "return \"b\"", replace: "return \"c\"" }]
- id: M-2
  title: survivor <img src=x>
  killed_by: [H-1]
  edits: [{ file: a.go, find: "x > 1", replace: "x > 2" }]
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: H-1
    name: the function's last answer
    steps:
      - { id: s, do: cli.run, waive: { EXE-07: "the count is the claim" }, with: { command: a }, expect: { equal: { $.exit_code: 0, $.stdout_text: "1\n" } } }
      - { id: r, do: cli.run, with: { command: show }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }
Y
commit html
printf 'mode: set\nexample.com/m/a.go:3.22,4.11 1 1\nexample.com/m/a.go:4.11,6.3 1 0\nexample.com/m/a.go:7.2,7.12 1 1\n' >"$tmp/cover.txt"
printf 'module example.com/m\n\ngo 1.26\n' >go.mod
commit module
lines=3 say mutate '(killed|survived) +[0-9]+|RESULT: [A-Z]+' proctor mutate --no-progress --report "$tmp/mutants.json"
say pages "[0-9]+ [a-z]*pages?[^;:]*" proctor mutants html "$tmp/mutants.json" --out "$tmp/pages" --coverage "$tmp/cover.txt"
for want in '50\.0% (1 of 2)' 'never ran' '&lt;script&gt;' '&lt;img src=x&gt;' '<script' '<img'; do
	echo "$want: $(cat "$tmp"/pages/*.html | grep -o "$want" | wc -l | tr -d ' ')"
done
