#!/bin/sh
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
value=lg~cut~début~7171
filled() { head -c "$1" /dev/zero | tr '\0' x; }
case $LOGS_CUT in
begun) exit 0 ;;
known)
	printf 'TOKEN=%s\n' "$value" >"$PROCTOR_ENV_FILE"
	printf 'token %s' "$value"
	filled "$((1048576 - 9))"
	;;
tail)
	printf 'TOKEN=%s\n' "$value" >"$PROCTOR_ENV_FILE"
	printf 'token %s' "$value"
	filled "$((65536 - 9))"
	;;
block)
	printf 'starting\nkey: %s\nafter\n' "$LOGS_KEY_SECRET"
	;;
passed)
	printf 'key: %s\nafter ' "$LOGS_KEY_SECRET"
	filled 65200
	;;
later)
	if [ "$PROCTOR_INSTANCE" = 2 ]; then
		n=0
		until grep -q '"script failed"' "$HOME"/.proctor/logs/*; do
			n=$((n + 1))
			[ "$n" -lt 300 ] || exit 1
			sleep 0.1
		done
		exit 0
	fi
	printf 'token %s' "$value"
	filled "$((1048576 - 9))"
	;;
lines)
	n=0
	while [ "$n" -lt 30 ]; do
		filled 50000
		echo "line $n"
		n=$((n + 1))
	done
	;;
esac
exit 1
