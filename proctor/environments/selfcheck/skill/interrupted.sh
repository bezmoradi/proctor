#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/skill/lib.sh
half=0
left=0
for signal in TERM INT KILL; do
	for from in nothing 0.30.0; do
		for wait in 0 0.01 0.02 0.025 0.03 0.04 0.05 0.07; do
			rm -rf "$agents"
			[ "$from" = nothing ] || release "$from"
			python3 -c '
import signal, subprocess, sys, time
p = subprocess.Popen(["proctor", "skill", "install"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
time.sleep(float(sys.argv[2]))
p.send_signal(getattr(signal, "SIG" + sys.argv[1]))
p.wait()
' "$signal" "$wait"
			find "$agents" -name '.proctor-skill-*' -print 2>/dev/null | grep -q . && {
				[ "$signal" = KILL ] || left=$((left + 1))
				[ -z "$(find "$agents/skills" -name '.proctor-skill-*')" ] || left=$((left + 1))
			}
			proctor skill install >"$tmp/out" 2>&1 || {
				half=$((half + 1))
				shown <"$tmp/out"
			}
		done
	done
done
echo "$half half skills, $left temporary folders left behind"
