#!/bin/sh
here=$(pwd)
dir=proctor/environments/selfcheck/review
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
export lines=20
base() {
	repo "$1"
	cat >"$tmp/config" <<'Y'
project: review-commands
manifest: manifest.yaml
drivers: { cli: { official: cli, policy: { commands: { hi: { program: echo, args: [hi], kind: observe } } } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
	cp "$tmp/config" proctor/proctor.yaml
	cat >proctor/env/up.sh <<'S'
#!/bin/sh
cat "$(dirname "$0")/binding" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
S
	echo 'environment: staging' >proctor/env/binding
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: C-1
    name: it greets
    steps: [{ id: s, do: cli.run, with: { command: hi }, expect: { equal: { $.exit_code: 0, $.stdout_text: "hi\n" } } }]
Y
}

base keys
for key in invariants requires redaction protected_paths fixtures relations secrets mutation; do
	{
		cat "$tmp/config"
		echo "$key:"
	} >proctor/proctor.yaml
	say "empty $key" "[a-z_]+ has no value; [^(]*|RESULT: [A-Z]+" proctor validate
done
{
	cat "$tmp/config"
	echo 'redaction: { json_paths: }'
} >proctor/proctor.yaml
say 'empty json_paths' "[a-z_]+ has no value; [^(]*|RESULT: [A-Z]+" proctor validate

base binding
bound() {
	label=$1
	printf '%b\n' "environment: staging\n$2" >proctor/env/binding
	say "bound $label" 'binding: [^;(]*|^Target: .*|RESULT: [A-Z]+' proctor run --no-progress
}
bound nothing-more ''
bound other-driver 'drivers: { cil: { wrapper: [/bin/sh] } }'
bound other-identity 'identities: { eve: { token_env: HOME } }'
bound other-secret 'secrets: { key: { env: HOME } }'
bound extra-log 'app_logs: { file: /tmp/x }'
echo "target in JSON: $(proctor run --no-progress --json 2>/dev/null | tr -d ' \n' | grep -o '"target":"[a-z]*"' | sort -u | tr '\n' ' ')"
{
	cat "$tmp/config"
	echo 'app_logs: {}'
} >proctor/proctor.yaml
bound no-log ''
bound two-logs 'app_logs: { file: /tmp/x, otel: "http://127.0.0.1:9" }'

base ci
echo 'mutation: { mutants: mutants.yaml }' >>proctor/proctor.yaml
echo '- { id: M-1, title: t, edits: [{ file: a.txt, find: a, replace: b }] }' >proctor/mutants.yaml
echo a >a.txt
commit ci
refuses() {
	label=$1
	shift
	say "ci $label" '(CI|GITHUB_ACTIONS) is set' env "$@"
}
refuses mutate CI= proctor mutate
refuses approve CI= proctor approve C-1
refuses pin CI= proctor drivers pin
refuses rehearse CI= proctor run --authoritative --rehearse --base HEAD --report "$tmp/r.json"
refuses mutate-github GITHUB_ACTIONS= proctor mutate
say screenshots 'MODE-08' proctor run --authoritative --base HEAD --report "$tmp/r.json" --browser-screenshots "$tmp/shots"
say screenshots-rehearsal 'MODE-08' proctor run --authoritative --rehearse --base HEAD --report "$tmp/r.json" --browser-screenshots "$tmp/shots"

if [ -c /dev/full ]; then
	full() {
		label=$1
		shift
		"$@" >/dev/full 2>"$tmp/said"
		echo "full $label: exit $?: $(grep -c 'no space left on device' "$tmp/said")"
	}
	full features proctor version --features
	full completion proctor completion bash
	sed 's/"hi\\n"/"ho\\n"/' proctor/specs/a.yaml >"$tmp/x" && cp "$tmp/x" proctor/specs/a.yaml
	full diff proctor diff --brief --base HEAD --working-tree
	full diff-json proctor diff --json --base HEAD --working-tree
	full failed-run proctor run --no-progress --json
else
	echo 'full: this machine has no /dev/full'
fi

bin=$(dirname "$(command -v proctor)")
mkdir "$tmp/copy" && cp -R "$bin/proctor" "$bin"/proctor-sims-linux-* "$tmp/copy/" || exit 9
export PROCTOR_RELEASE_DOWNLOADS=http://127.0.0.1:9
say sims-download 'exit' "$tmp/copy/proctor" sims download --platform linux/arm64 "$tmp/out"
echo "written: $(ls "$tmp/out" | tr '\n' ' ')"
echo x >>"$tmp/copy/proctor-sims-linux-arm64/proctor-spy"
say sims-changed 'proctor-spy has SHA-256|this proctor pins' "$tmp/copy/proctor" sims download --platform linux/arm64 "$tmp/other"
echo "written: $(ls "$tmp/other" 2>/dev/null | tr '\n' ' ')"

holder() {
	repo "$1"
	mkdir -p proctor/drivers/reader .github
	printf '* @owner\n' >.github/CODEOWNERS
	cp "$here/$dir/reader.py" proctor/drivers/reader/driver.py
	cat >proctor/proctor.yaml <<'Y'
project: review-holder
manifest: manifest.yaml
drivers: { reader: { command: [python3, driver.py], operations: { read: observe }, policy: {} } }
environment: { up: env/up.sh, down: env/down.sh }
Y
	cat >proctor/env/up.sh <<S
#!/bin/sh
printf 'environment: review\nprograms: { app: { path: "$tmp/app", built_sha256: $app_sum } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: D-1
    name: the driver answers
    steps: [{ id: s, do: reader.read, with: { what: from-base }, expect: { equal: { $.said: from-base } } }]
Y
	commit base
}
turn() {
	sed "$2" "$1" >"$tmp/x" && cp "$tmp/x" "$1"
}
echo program >"$tmp/app"
app_sum=$(python3 -c 'import hashlib, sys; print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())' "$tmp/app")
source=proctor/drivers/reader/driver.py
rules='INT-(13|21|24)|is a symbolic link|\.git(ignore|attributes) file|protocol [0-9][^;,.]*|RESULT: [A-Z]+'
holder folder
say driver-plain "$rules" proctor validate
for made in link .gitignore .gitattributes; do
	if [ "$made" = link ]; then
		ln -s /etc/hosts proctor/drivers/reader/link
	else
		echo '*.md text' >"proctor/drivers/reader/$made"
	fi
	say "driver-folder $made" "$rules" proctor validate
	git add -Af && git commit -qm "$made"
	say "driver-folder $made at a commit" "$rules" proctor validate --commit HEAD
	git reset -q --hard HEAD~1
done
turn "$source" 's/"kind": "observe"/"kind": "act"/'
say driver-kind "$rules" proctor validate
git checkout -q .
turn proctor/proctor.yaml 's/read: observe/read: observe, write: act/'
say driver-operation "$rules" proctor validate
git checkout -q .
turn "$source" 's/^PROTOCOL = .*/PROTOCOL = 1/'
say driver-protocol "$rules" proctor validate
git checkout -q .
turn "$source" 's/"problems": \[\]/"problems": [], "no_state_change": True/'
turn "$source" 's/"kind": "observe"/"kind": "act"/'
turn proctor/proctor.yaml 's/read: observe/read: act/'
say driver-no-state-change "$rules|no_state_change" proctor validate
git checkout -q .

turn "$source" 's/"said": said/"said": "from-head"/'
commit head
rehearse() {
	say "$1" '^(PASS|FAIL|ERROR|NOT_RUN) +D-[0-9]|driver_not_in_base|FROM BASE|RESULT: [A-Z]+' proctor run --authoritative --rehearse --base HEAD~1 --report "$tmp/r.json"
}
rehearse driver-from-base
holder added
mkdir proctor/drivers/late
cp "$source" proctor/drivers/late/driver.py
turn proctor/proctor.yaml 's/drivers: {/drivers: { late: { command: [python3, driver.py], operations: { read: observe }, policy: {} },/'
turn proctor/specs/a.yaml '$s/$/\
  - id: D-2\
    name: the new driver answers\
    steps: [{ id: s, do: late.read, with: { what: from-head }, expect: { equal: { $.said: from-head } } }]/'
commit added
rehearse driver-not-in-base
