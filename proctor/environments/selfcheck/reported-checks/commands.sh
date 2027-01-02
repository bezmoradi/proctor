#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo commands

suite() {
	{
		printf 'project: reported-commands\nmanifest: manifest.yaml\nenvironment: { up: env/up.sh, down: env/down.sh }\ndrivers:\n'
		for part; do
			printf '  %s:\n    official: cli\n    policy:\n      commands:\n' "${part%%:*}"
			n=0
			while [ "$n" -lt "${part#*:}" ]; do
				n=$((n + 1))
				printf '        c%s: { program: echo, args: [hello], kind: observe }\n' "$n"
			done
		done
	} >proctor/proctor.yaml
	{
		printf 'scenarios:\n  - id: C-1\n    name: every command\n    steps:\n'
		for part; do
			n=0
			while [ "$n" -lt "${part#*:}" ]; do
				n=$((n + 1))
				printf '      - { id: %s-%s, do: %s.run, with: { command: c%s }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: hello } } }\n' "${part%%:*}" "$n" "${part%%:*}" "$n"
			done
		done
	} >proctor/specs/a.yaml
}

suite cli:501
lines=2 say too-many 'commands declares .*|RESULT: [A-Z]+' proctor validate
suite cli:449
lines=2 say below-the-note 'driver .* declares .*|RESULT: [A-Z]+' proctor validate
suite cli:450 more:1
lines=2 say near 'driver .* declares .*|RESULT: [A-Z]+' proctor validate
suite cli:500
lines=2 say full 'driver .* declares .*|RESULT: [A-Z]+' proctor validate
HOME=$tmp say run 'RESULT: .*' proctor run --brief --no-progress
