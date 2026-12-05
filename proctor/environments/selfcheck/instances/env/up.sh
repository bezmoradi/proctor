#!/bin/sh
set -eu
started() {
	c=$(cat "/proc/$1/comm" 2>/dev/null || ps -o comm= -p "$1" 2>/dev/null) || return 1
	case $c in *sleep) return 0 ;; esac
	return 1
}
d=${TMPDIR:-/tmp}
find "$PROCTOR_INSTANCE_DIR" -mindepth 1 -delete
printf '%s\n' "$PROCTOR_INSTANCE_NAME" >"$d/proctor-selfcheck-$PROCTOR_INSTANCE_NAME"
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
if [ "$PROCTOR_INSTANCE" = 2 ]; then
	sleep 600 >/dev/null 2>&1 &
	i=0
	until started $! || [ $i -ge 100 ]; do sleep 0.05; i=$((i + 1)); done
fi
