#!/bin/sh
set -eu
started() {
	c=$(cat "/proc/$1/comm" 2>/dev/null || ps -o comm= -p "$1" 2>/dev/null) || return 1
	case $c in *sleep) return 0 ;; esac
	return 1
}
[ -d "$PROCTOR_INSTANCE_DIR" ] && [ -z "$(ls -A "$PROCTOR_INSTANCE_DIR")" ] || { echo "PROCTOR_INSTANCE_DIR isn't an empty folder" >&2; exit 9; }
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
sleep 600 >/dev/null 2>&1 &
i=0
until started $! || [ $i -ge 100 ]; do sleep 0.05; i=$((i + 1)); done
