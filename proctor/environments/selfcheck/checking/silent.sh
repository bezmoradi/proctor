#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
installed=$(dirname "$(command -v proctor)")
checked() (
	programs=$tmp/$1
	mkdir "$programs"
	cp -p "$installed/proctor" "$installed/proctor-driver-cli" "$programs/" || exit 9
	cat >"$programs/deaf.py" <<'P'
import subprocess
import sys

real = subprocess.Popen([sys.argv[1]], stdin=subprocess.PIPE, text=True)
for line in sys.stdin:
    if '"method":"validate"' not in line:
        real.stdin.write(line)
        real.stdin.flush()
real.stdin.close()
real.wait()
P
	repo "suite-$1"
	mkdir -p proctor/drivers/a_silence
	cp "$here/proctor/environments/selfcheck/checking/silent.py" proctor/drivers/a_silence/driver.py
	cat >proctor/proctor.yaml <<Y
project: silent
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  a_silence: { command: [python3, driver.py, "$programs", $1], operations: { read: observe }, policy: {} }
  cli: { official: cli, policy: { commands: { see: { program: echo, args: [seen], kind: observe } } } }
Y
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: FIRST, name: silences the other driver, steps: [{ id: read, do: a_silence.read, expect: { equal: { $.x: 1 } } }] }
  - { id: SEEN, name: sees a word, steps: [{ id: see, do: cli.run, with: { command: see }, expect: { equal: { $.exit_code: 0, $.stdout_text: "seen\n" } } }] }
Y
	commit base
	said "$1" validate
	if [ "$1" = once ]; then
		rm "$programs/silenced"
		said "$1" run --report "$tmp/report.json" --no-progress
		python3 -I -c 'import json, sys; print("the report:", [(d["name"], r["after"], r["result"]) for d in json.load(open(sys.argv[1])).get("drivers", []) for r in d.get("restarts", [])])' "$tmp/report.json"
	fi
)

said() {
	"$programs/proctor" "$2" ${3:+"$3" "$4" "$5"} >"$tmp/said-$1" 2>&1
	echo "silent $1, $2: exit $?"
	grep -E "^(ERROR|INVALID|RESULT|Driver )" "$tmp/said-$1" | sed -E "s/load was [0-9]+ on [0-9]+ processors?/load was N on N processors/"
}
checked once >"$tmp/once.txt" &
checked always >"$tmp/always.txt" &
wait
cat "$tmp/once.txt" "$tmp/always.txt"
