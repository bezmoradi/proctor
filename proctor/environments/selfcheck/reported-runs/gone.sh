#!/bin/sh
. proctor/environments/selfcheck/reported-runs/lib.sh
export HOME=$tmp/home GOMAXPROCS=2
unset CI GITHUB_ACTIONS
mkdir "$HOME" "$tmp/at"
at=$tmp/at
repo gone
cat >proctor/proctor.yaml <<'Y'
project: gone
manifest: manifest.yaml
mutation: { mutants: mutants.yaml }
discovery: discovery.yaml
drivers: { cli: { official: cli, policy: { commands: { app: { program: sh, args: [app.sh], file_args: [], timeout: 1m, kind: observe, targets: [items] }, sized: { program: sh, args: [app.sh], file_args: [], timeout: 1m, kind: observe, targets: [items], extra_args: 1 } } } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >app.sh <<A
echo \$PPID >"$at/driver"
[ ! -e "$at/hang" ] || { echo \$\$ >"$at/new" && mv "$at/new" "$at/app" && exec sleep 300; }
[ ! -e "$at/slow" ] || sleep 1
echo ok
A
cat >proctor/env/up.sh <<U
#!/bin/sh
echo up >>"$at/ran"
printf 'environment: review\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
[ ! -e "$at/hang-up" ] || { echo \$\$ >"$at/new" && mv "$at/new" "$at/app" && exec sleep 300; }
U
cat >proctor/env/down.sh <<D
#!/bin/sh
if [ -e "$at/hold-down" ]; then
	: >"$at/down"
	until [ -e "$at/go" ]; do sleep 0.1; done
fi
echo down >>"$at/ran"
D
cat >proctor/mutants.yaml <<'Y'
- { id: M-1, title: another answer, edits: [{ file: app.sh, find: echo ok, replace: echo no }], killed_by: [A-1] }
Y
cat >proctor/discovery.yaml <<'Y'
version: 1
seeds: [1]
budget: { cases: 3, wall: 5m, shrink: 0 }
cases:
  - table: T-01
    domains: { size: { int: { min: 0, max: 100 } } }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: A-1, name: one, steps: [{ id: s, do: cli.run, with: { command: app }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }] }
  - { id: A-2, name: two, steps: [{ id: s, do: cli.run, with: { command: app }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }] }
tables:
  - id: T-01
    name: three
    steps: [{ id: s, do: cli.run, with: { command: sized, args: ["${row.size}"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }]
    columns: [case, size]
    rows: [[T-1, "5"]]
Y
commit base

fresh() {
	rm -rf "${at:?}"/* "${TMPDIR:?}"/* "$HOME/.proctor"
	for f in "$@"; do : >"$at/$f"; done
}

left() {
	echo "  scripts: $(xargs <"$at/ran")"
	for program in app driver; do
		if [ -e "$at/$program" ]; then
			n=0
			while kill -0 "$(cat "$at/$program")" 2>/dev/null; do
				n=$((n + 1))
				[ "$n" -lt 50 ] || {
					echo "  the $program still runs"
					kill -9 "$(cat "$at/$program")"
				}
				sleep 0.1
			done
		fi
	done
	(cd "$TMPDIR" && find . -mindepth 1 -maxdepth 1 ! -name proctor-instances ! -name proctor-received | sed 's/^/  left in TMPDIR: /')
}

its_log() {
	find "$HOME/.proctor/logs" -type f | while read -r log; do
		grep -E "$1" "$log" | grep -oE "$2" | sed 's/^/  its log: /'
	done
}

closes() {
	label=$1 hang=$2
	shift 2
	fresh "$hang"
	proctor "$@" >"$tmp/said" 2>&1 &
	pid=$!
	until_there "$at/app"
	kill -HUP "$pid"
	wait "$pid" 2>/dev/null
	echo "$label, and the terminal closes: exit $?"
	grep -oE 'interrupted \([^)]*\)' "$tmp/said" | sort -u | sed 's/^/  /'
	left
	[ "$1" = env ] || its_log 'command interrupted' '"why":"[^"]*"'
}

leaves() {
	label=$1 read=$2
	shift 2
	fresh slow
	{
		proctor "$@" 2>&1
		echo "$?" >"$tmp/code"
	} | $read >/dev/null
	echo "$label: exit $(cat "$tmp/code")"
	left
	[ "$1" = env ] || its_log 'command ended' '"output_not_written":[a-z]*'
}
