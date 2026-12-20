#!/bin/sh
set -u
d=$(mktemp -d) || exit 9
TMPDIR=$d proctor run -c proctor/environments/selfcheck/run-interrupted/proctor.yaml --no-progress --report "$d/report.json" > "$d/out.txt" 2>&1 &
pid=$!
i=0
while [ ! -e "$d/sampled" ] && [ "$i" -lt 300 ] && kill -0 "$pid" 2> /dev/null; do
	sleep 0.1
	i=$((i + 1))
done
sleep 1
kill -INT "$pid"
wait "$pid"
echo "run exit $?" >&2
cat "$d/out.txt" >&2
cat "$d/report.json"
rm -rf "$d"
