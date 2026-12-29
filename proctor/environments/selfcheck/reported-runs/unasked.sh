#!/bin/sh
tmp=$(mktemp -d) || exit 9
unread=$PWD/proctor/environments/selfcheck/reported-runs/unread.py
. proctor/environments/selfcheck/reported-runs/lib.sh
unset CI GITHUB_ACTIONS
repo unasked
config
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: A-1, name: one, transcript: true, steps: [{ id: s, do: cli.run, with: { command: look, args: [ok] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }] }
  - { id: A-2, name: two, transcript: true, steps: [{ id: s, do: cli.run, with: { command: look, args: [ok] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }] }
Y
commit base
proctor run --no-progress >/dev/null 2>&1
echo "run: exit $?"

approved() { echo "  approved files: $(find proctor/approved -type f 2>/dev/null | wc -l | tr -d ' ')"; }

for which in A-1 --all; do
	echo "approve $which without a reader: $(python3 -I "$unread" proctor approve "$which")"
	approved
done
cat >"$tmp/typed.py" <<'P'
import os, pty, sys

typed, stdin = pty.openpty()
os.write(typed, b"y\ny\n")
os.set_inheritable(typed, True)
os.dup2(stdin, 0)
os.execvp(sys.argv[1], sys.argv[1:])
P
to_full_file python3 -I "$tmp/typed.py" proctor approve --all 2>"$tmp/said"
echo "approve --all to a full disk: exit $?"
sed 's/^/  /' "$tmp/said"
approved
