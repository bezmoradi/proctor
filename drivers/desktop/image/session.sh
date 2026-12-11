#!/bin/sh
set -eu
state=/tmp/proctor-desktop
mkdir -p "$state" "$XDG_RUNTIME_DIR"
chmod 700 "$XDG_RUNTIME_DIR"
rm -f "$state/ready" "/tmp/.X${DISPLAY#:}-lock" "/tmp/.X11-unix/X${DISPLAY#:}" "${DBUS_SESSION_BUS_ADDRESS#unix:path=}"
rm -rf "$XDG_RUNTIME_DIR/pulse"

wait_for() {
	what=$1
	shift
	i=0
	until "$@" >/dev/null 2>&1; do
		i=$((i + 1))
		if [ "$i" -ge 100 ]; then
			echo "proctor-desktop-session: $what didn't start within 10 s; its log is in $state" >&2
			exit 1
		fi
		sleep 0.1
	done
}

Xvfb "$DISPLAY" -screen 0 "$PROCTOR_DESKTOP_SCREEN" -nolisten tcp -noreset >"$state/xvfb.log" 2>&1 &
dbus-daemon --session --address="$DBUS_SESSION_BUS_ADDRESS" --nofork --nopidfile >"$state/dbus.log" 2>&1 &
pulseaudio --daemonize=yes --exit-idle-time=-1 -n -F /etc/proctor-desktop/pulse.pa --log-target="file:$state/pulse.log"

wait_for "the X server $DISPLAY" xdotool getmouselocation
wait_for "the session bus" dbus-send --session --dest=org.freedesktop.DBus --type=method_call --print-reply / org.freedesktop.DBus.ListNames
wait_for "PulseAudio" pactl info
dbus-send --session --dest=org.a11y.Bus --type=method_call --print-reply /org/a11y/bus org.a11y.Bus.GetAddress >/dev/null 2>&1 || true

touch "$state/ready"
exec "$@"
