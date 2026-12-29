#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo base
printf 'project: meant\nmanifest: manifest.yaml\nmutation: { mutants: mutants.yaml }\nenvironment: { up: env/up.sh, down: env/down.sh }\ndrivers:\n  cli: { official: cli, policy: { commands: { ok: { program: echo, args: [hello], kind: observe } } } }\n' >proctor/proctor.yaml
scenario() {
	printf '  - id: %s\n    name: a greeting\n    steps:\n      - { id: ok, do: cli.run, with: { command: ok }, expect: { equal: { $.exit_code: 0, $.stdout_text: "hello\\n" } } }\n' "$1"
}
{
	echo 'scenarios:'
	scenario A-1
} >proctor/specs/a.yaml
echo hello >word.txt

mutants() { sed 's/$/, edits: [{ file: word.txt, find: hello, replace: bye }] }/' >proctor/mutants.yaml; }

edited() {
	echo "== $1"
	rm -rf "$tmp/head"
	cp -R "$tmp/base" "$tmp/head" && cd "$tmp/head" || exit 9
}

listed() {
	proctor diff --base-dir "$tmp/base" --head-dir "$tmp/head" >"$tmp/said" 2>&1 || cat "$tmp/said"
	grep -E '^  (mutant_|scenario_kills)' "$tmp/said" || echo "nothing about the mutants"
}

mutants <<'Y'
- { id: M-01, title: another word, killed_by: [{ scenario: A-1, step: ok, check: equal $.stdout_text }]
Y
edited the-step-alone
mutants <<'Y'
- { id: M-01, title: another word, killed_by: [{ scenario: A-1, step: ok }]
Y
listed
edited the-scenario-alone
mutants <<'Y'
- { id: M-01, title: another word, killed_by: [A-1]
Y
listed
edited a-new-scenario-with-a-mutant-that-names-its-step
scenario A-2 >>proctor/specs/a.yaml
mutants <<'Y'
- { id: M-01, title: another word, killed_by: [{ scenario: A-1, step: ok, check: equal $.stdout_text }]
- { id: M-02, title: another word, killed_by: [{ scenario: A-2, step: ok }]
Y
listed
edited a-new-scenario-no-mutant-names
scenario A-2 >>proctor/specs/a.yaml
listed
edited now-harmless
mutants <<'Y'
- { id: M-01, title: another word, harmless: true
Y
listed
rm -rf "$tmp/base" && mv "$tmp/head" "$tmp/base"
edited no-longer-harmless
mutants <<'Y'
- { id: M-01, title: another word, killed_by: [A-1]
Y
listed
edited another-harmless-edit
sed 's/replace: bye/replace: "hello "/' "$tmp/base/proctor/mutants.yaml" >proctor/mutants.yaml
listed
edited the-harmless-edit-removed
mutants <<'Y'
- { id: M-02, title: another word
Y
listed
