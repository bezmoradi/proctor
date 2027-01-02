#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
later='b c d e f'

suite() {
	repo "$1"
	echo 'scenarios: [{ id: ONE, name: a word, steps: [{ id: see, do: cli.run, with: { command: see }, expect: { equal: { $.exit_code: 0, $.stdout_text: "seen\n" } } }] }]' >proctor/specs/a.yaml
	printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n' >proctor/manifest.yaml
	cat >proctor/proctor.yaml <<Y
project: $1
manifest: manifest.yaml
environment: { prepare: env/prepare.sh, up: env/up.sh, down: env/down.sh, instances: { max: $2 } }
drivers: { cli: { official: cli, policy: { commands: { see: { program: echo, args: [seen], kind: observe } } } } }
Y
	cat >proctor/env/prepare.sh <<S
#!/bin/sh
echo "\$RUN" >>"$tmp/$1.order"
until [ -e "$tmp/$1.go" ]; do sleep 0.1; done
S
	chmod +x proctor/env/prepare.sh
	commit base
}
first_in_line() {
	suite "$1" "$2"
	RUN=a proctor run --no-progress >/dev/null 2>&1 &
	until_there "$tmp/$1.order"
	for run in $later; do
		RUN=$run proctor run --no-progress >/dev/null 2>"$tmp/$1.$run" &
		until grep -q waiting "$tmp/$1.$run"; do sleep 0.1; done
	done
	: >"$tmp/$1.go"
	wait
	echo "$1: $(paste -sd ' ' - <"$tmp/$1.order")"
	sed -n 's/.* until it ends; \(.*\)/\1/p' "$tmp/$1.f"
	echo "turns left: $(($(find "${TMPDIR:-/tmp}/proctor-instances/$1" -name '*.turn-*' | wc -l)))"
}
first_in_line numbers 1
first_in_line prepare 6
