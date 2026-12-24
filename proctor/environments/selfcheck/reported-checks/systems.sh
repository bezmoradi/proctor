#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
case $(uname -s) in
Darwin) here=darwin other=linux ;;
*) here=linux other=darwin ;;
esac
repo systems
cat >proctor/proctor.yaml <<'Y'
project: reported-systems
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli: { official: cli, policy: { commands: { hello: { program: echo, args: [hello], kind: observe } } } }
Y

scenarios() {
	echo 'scenarios:'
	n=0
	for list; do
		n=$((n + 1))
		printf '  - id: S-%s\n    name: says hello\n    os: %s\n    steps:\n      - { id: hello, do: cli.run, with: { command: hello }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: hello } } }\n' "$n" "$list"
	done
}

names() {
	sed "s/$here/HERE/g; s/$other/OTHER/g"
}

note='[0-9]+ scenarios? runs? only on .*|RESULT: [A-Z]+'
scenarios "[$here]" "[$other]" >proctor/specs/a.yaml
lines=2 say one "$note" proctor validate | names
scenarios "[$here]" "[$other]" "[$other]" >proctor/specs/a.yaml
lines=2 say two "$note" proctor validate | names
say json '"os_note": "[0-9]+ scenarios' proctor validate --json
scenarios "[$here]" "[$here, $other]" >proctor/specs/a.yaml
lines=2 say all "$note" proctor validate
say all-json '"os_note"' proctor validate --json
