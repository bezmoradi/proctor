#!/bin/sh
. proctor/environments/selfcheck/review/lib.sh
share=${share:-1/1}

project() {
	repo "$1"
	printf 'project: prove\nmanifest: manifest.yaml\nenvironment: { up: env/up.sh, down: env/down.sh }\ndrivers:\n  cli: { official: cli, policy: { commands: { ok: { program: echo, args: [hello], kind: observe } } } }\n' >proctor/proctor.yaml
	printf 'specifications:\n  - { id: a, path: specs/a.yaml }\nproofs:\n  - { id: rules, path: proofs/rules.yaml }\n' >proctor/manifest.yaml
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: a command that greets
    steps:
      - { id: ok, do: cli.run, with: { command: ok }, expect: { equal: { $.exit_code: 0, $.stdout_text: "hello\n" } } }
Y
	mkdir -p proctor/proofs calc
	printf 'module example.invalid/calc\n\ngo 1.24\n' >go.mod
}

code() {
	{
		printf 'package calc\n\n'
		cat
	} >"${1:-calc/calc.go}"
}

every_rule() {
	{
		echo 'proofs:'
		cat
	} >proctor/proofs/rules.yaml
}

rules() {
	awk -v share="$share" '
		BEGIN { split(share, of, "/") }
		/^  - / { rules++ }
		{ text[NR] = $0; rule[NR] = rules }
		END { for (n = 1; n <= NR; n++) if (of[2] == 1 || int((rule[n] - 1) * of[2] / rules) + 1 == of[1]) print text[n] }' | every_rule
}

in_share() {
	calls=$((${calls:-0} + 1))
	[ $((calls % ${share#*/})) = $((${share%/*} % ${share#*/})) ]
}

prove() {
	proctor prove --log off "$@" >"$tmp/said" 2>&1
	code=$?
	sed -E "/^  trusts: /d; s#$tmp#TMP#g; s#(linux|darwin)/(amd64|arm64)#SYSTEM#g; s#agree in [0-9]+ cases?#agree in N cases#; s#within [0-9]+ turns?#within N turns#; s#at most [0-9]+ items? in#at most N items in#" "$tmp/said"
	echo "exit $code"
}

verdicts() { proctor prove --log off 2>&1 | grep -E "^(PROVEN|UNKNOWN|BROKEN|  (why|trusts))"; }

without_totals() { proctor prove --log off 2>&1 | grep -vE "^  compared|^(int and uint|$)"; }

go_wrapper() {
	real=$(command -v go) || exit 9
	mkdir "$tmp/go" || exit 9
	{
		printf '#!/bin/sh\nreal="%s" tmp="%s" top="%s"\n' "$real" "$tmp" "$r"
		cat
	} >"$tmp/go/go"
	chmod 755 "$tmp/go/go"
	PATH=$tmp/go:$PATH
}

stateless() { sed -E 's/: from .*, which the loop may never reach/: STATE/'; }
