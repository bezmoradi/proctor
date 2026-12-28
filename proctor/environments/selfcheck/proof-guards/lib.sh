#!/bin/sh
. proctor/environments/selfcheck/review/lib.sh
folder=proctor/proofs

base() {
	base=$tmp/base
	mkdir -p "$base/proctor/specs" "$base/proctor/proofs" || exit 9
	cd "$base" || exit 9
	printf 'project: proofs\nmanifest: manifest.yaml\ndrivers:\n  cli: { official: cli, policy: { commands: { ok: { program: echo, args: [hello], kind: observe } } } }\n' >proctor/proctor.yaml
	manifest money dates
	printf 'scenarios:\n  - id: A-1\n    name: a command that greets\n    steps:\n      - { id: ok, do: cli.run, with: { command: ok }, expect: { equal: { $.exit_code: 0 } } }\n' >proctor/specs/a.yaml
	cat >proctor/proofs/money.yaml <<'Y'
proofs:
  - id: LIMIT-001
    name: a charge stays under the limit
    function: internal/billing.Charge
    requires: ["spent >= 0", "limit >= spent"]
    ensures: ["result <= limit", "result >= spent"]
  - id: FEE-001
    name: a fee is never negative
    function: internal/billing.Fee
    ensures: ["result >= 0"]
Y
	cat >proctor/proofs/dates.yaml <<'Y'
proofs:
  - id: DAY-001
    name: a month has no more than 31 days
    function: internal/dates.Days
    ensures: ["result <= 31"]
Y
}

manifest() {
	printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n' >proctor/manifest.yaml
	[ $# -eq 0 ] || echo 'proofs:' >>proctor/manifest.yaml
	for id in "$@"; do
		echo "  - { id: $id, path: proofs/$id.yaml }" >>proctor/manifest.yaml
	done
}

edited() {
	echo "== $1"
	head=$tmp/head
	rm -rf "$head"
	cp -R "$base" "$head" && cd "$head" || exit 9
}

change() {
	file=$folder/$1
	shift
	sed "$@" "$file" >"$tmp/changed" || exit 9
	if cmp -s "$tmp/changed" "$file"; then
		echo "the edit changed nothing"
		exit 9
	fi
	mv "$tmp/changed" "$file"
}

listed() {
	proctor diff --base-dir "$base" --head-dir "$head" "$@" >"$tmp/said" 2>&1
	code=$?
	sed -n -e '/^Weakenings/,/^$/p' -e '/^Changed actions/,/^$/p' "$tmp/said" | sed -e '/^$/d' -e '/^Changed actions/s/.*/Other changes:/' -e "s#$tmp#TMP#g"
	[ "$code" -eq 0 ] || sed "s#$tmp#TMP#g" "$tmp/said"
	grep -q '^Weakenings' "$tmp/said" || echo "no weakenings"
}
