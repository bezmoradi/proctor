#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo only
cat >proctor/proctor.yaml <<'Y'
project: only
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers: { cli: { official: cli, policy: { commands: { say: { program: echo, args: [], kind: observe, extra_args: 1 }, rest: { program: echo, args: [], kind: observe } } } } }
Y
printf 'specifications:\n  - { id: login, path: specs/login.yaml }\n  - { id: cart, path: specs/cart.yaml }\n' >proctor/manifest.yaml
cat >proctor/specs/login.yaml <<'Y'
scenarios:
  - { id: login-01-opens, name: opens, steps: [{ id: see, do: cli.run, with: { command: say, args: [one] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "one\n" } } }] }
  - { id: login-02-stays, name: stays, steps: [{ id: see, do: cli.run, with: { command: say, args: [two] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "two\n" } } }] }
tables:
  - id: login-T01
    name: words
    steps: [{ id: see, do: cli.run, with: { command: say, args: ["${row.word}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "${row.word}\n" } } }]
    columns: [case, word]
    rows: [[word-a, a], [word-b, b]]
Y
cat >proctor/specs/cart.yaml <<'Y'
scenarios:
  - { id: cart-01-fills, name: the driver refuses it, steps: [{ id: see, do: cli.run, with: { command: say, args: [one, two] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: fills this cart with the things you asked for } } }] }
Y
shown() {
	echo "== $1"
	shift
	proctor "$@" >"$tmp/said" 2>&1
	code=$?
	sed -nE 's/^(INVALID|WARNING|Selection:|RESULT:|PROCTOR INVALID:|proctor [a-z]*:) */\1 /p' "$tmp/said" | grep -v 'log of this run' | cut -c 1-330
	echo "exit $code"
}
export HOME="$tmp"
shown "one scenario" validate --only login-01-opens
shown "one row, whose whole table is checked" validate --only login-T01/word-b
shown "a file and an id" validate --only ./proctor/specs/login.yaml,login
shown "the scenario that the driver refuses" validate --only cart
shown "the whole suite" validate
echo "== in JSON"
proctor validate --only login-T01 --json | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d["result"], d["exit_code"], d["selection"])'
for id in login- LOGIN-T01 login-01 stays login-02-stay specs/cart.yaml nothing-like-it "login-,carrt" ""; do
	shown "'$id'" validate --only "$id"
done
sed -i.bak 's/one, two/one/' proctor/specs/cart.yaml
sed -i.bak 's/, rest: .*observe } } } } }/ } } } }/' proctor/proctor.yaml
rm proctor/specs/cart.yaml.bak proctor/proctor.yaml.bak
shown "run with a part of an id" run --brief --no-progress --only login-
shown "run with a file" run --brief --no-progress --only proctor/specs/login.yaml
printf '  - { id: cart-02, name: not checked, steps: [] }\n' >>proctor/specs/cart.yaml
shown "a mistake elsewhere that needs no driver" validate --only login
cat >>proctor/specs/cart.yaml <<'Y'
tables:
  - id: cart-T01
    name: words after a setup
    setup: [{ id: before, do: cli.run, with: { command: say, args: [set] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: sets this cart up with the things you asked for } } }]
    steps: [{ id: see, do: cli.run, with: { command: say, args: ["${row.word}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "${row.word}\n" } } }]
    columns: [case, word]
    rows: [[word-c, c], [word-d, d]]
Y
shown "a warning in the setup of a table that isn't selected" validate --only login
shown "the same table, selected" validate --only cart-T01
shown "an unknown id beside another mistake" validate --only logn
