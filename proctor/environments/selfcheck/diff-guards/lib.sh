#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/proof-guards/lib.sh
folder=proctor

base() {
	base=$tmp/base
	mkdir -p "$base/proctor/specs" "$base/proctor/environments/sims" || exit 9
	cd "$base" || exit 9
	manifest
	cat >proctor/proctor.yaml
	printf 'scenarios:\n  - id: A-1\n    name: a command that greets\n    steps:\n      - { id: ok, do: cli.run, with: { command: ok }, expect: { equal: { $.exit_code: 0 } } }\n' >proctor/specs/a.yaml
}

shown() {
	listed | sed -e '/^Weakenings/d' -e 's#proctor/environments/##g' -e 's/  */ /g' -e 's/: a run given.*//' -e 's/: steps acting.*//' -e 's/: who must.*//' -e 's/; a sim stands.*//'
	sed -n '/^Drivers:/,/^$/p' "$tmp/said" | sed -e '/^$/d' -e 's/  */ /g'
}
