#!/bin/sh
set -eu
cp proctor/environments/selfcheck/interrupted-ready/environments/closed.yaml "$PROCTOR_INSTANCE_DIR/binding.yaml"
proctor=$PPID
(
	tries=0
	until pgrep -P "$proctor" -f proctor-driver-http >/dev/null; do
		tries=$((tries + 1))
		if [ "$tries" -gt 600 ]; then
			exit 1
		fi
		sleep 0.1
	done
	kill -INT "$proctor"
) >/dev/null 2>&1 &
