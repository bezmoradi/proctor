#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/lib.sh
repo keeper
cat >stay.sh <<S
echo \$\$ >"$tmp/stays"
exec sleep 300
S
cat >lose.sh <<S
keeper() {
	for p in \$(pgrep -P "\$1"); do
		case \$(ps -o args= -p "\$p") in
			*-process-keeper) echo "\$p" ;;
		esac
	done
}
lost=\$(keeper \$PPID)
kill -KILL "\$lost"
n=0
until now=\$(keeper \$PPID) && [ -n "\$now" ] && [ "\$now" != "\$lost" ]; do
	n=\$((n + 1))
	[ "\$n" -lt 50 ] || { echo none >"$tmp/other"; echo looked; exit; }
	sleep 0.1
done
echo another >"$tmp/other"
echo looked
S
echo 'kill -KILL $PPID' >die.sh
cat >proctor/proctor.yaml <<'Y'
project: keeper
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        stay: { program: sh, args: [stay.sh], file_args: [], kind: act, start: true, targets: [running] }
        lose: { program: sh, args: [lose.sh], file_args: [], kind: observe, targets: [running] }
        die: { program: sh, args: [die.sh], file_args: [], kind: observe }
environment: { up: env/up.sh, down: env/down.sh }
Y
echo 'scenarios:' >proctor/specs/a.yaml
scenario A-1 'the driver ends after its keeper did' <<'Y'
- { id: stay, do: cli.start, with: { command: stay }, as: running, expect: { equal: { $.started: true } }, waive: { EXE-07: the check reads what is left of it } }
- { id: lose, do: cli.run, with: { command: lose }, expect: { equal: { $.exit_code: 0, $.stdout_text: "looked\n" } } }
- { id: die, do: cli.run, with: { command: die }, expect: { equal: { $.exit_code: 0, $.stdout_text: "never\n" } } }
Y
commit base
lines=3 say run 'FAIL +[a-z]+ .*|ERROR +[a-z]+ |^RESULT: [A-Z]+' proctor run --no-progress
pid=$(cat "$tmp/stays")
n=0
while kill -0 "$pid" 2>/dev/null && [ "$n" -lt 50 ]; do
	n=$((n + 1))
	sleep 0.1
done
if kill -0 "$pid" 2>/dev/null; then
	kill -KILL "$pid"
	left='runs on'
fi
echo "after its keeper ended, the driver started $(cat "$tmp/other"); the program ${left:-ended} once the driver did"
