#!/bin/sh
case "$1" in
durations | map | table | bool | text | cell) ;;
*) echo "validate.sh: unknown case $1" >&2; exit 9 ;;
esac
d=$(mktemp -d "${TMPDIR:-/tmp}/round2e.XXXXXX") || exit 9
trap 'rm -rf "$d"' EXIT
cd "$d" || exit 9
git init -q || exit 9
proctor init --base-url http://127.0.0.1:1 >/dev/null || exit 9
case "$1" in
durations)
	echo 'time_limits: { max_call: 1m1.118s, max_window: 1m1.235s }' >>proctor/proctor.yaml || exit 9
	cat >>proctor/specs/health.yaml <<'SPEC' || exit 9
        timeout: 2m
      - id: settle
        do: http.request
        identity: anonymous
        with: { method: GET, path: /readyz }
        eventually: { within: 5m }
        expect:
          equal: { $.status: 200 }
      - id: poll
        do: http.request
        identity: anonymous
        with: { method: GET, path: /readyz }
        eventually: { within: 5s, every: 0.4ms }
        expect:
          equal: { $.status: 200 }
SPEC
	;;
map)
	cat >>proctor/specs/health.yaml <<'SPEC' || exit 9
          length: 3
SPEC
	;;
table)
	cat >>proctor/specs/health.yaml <<'SPEC' || exit 9
tables:
  - id: HLT-T01
    name: the health check answers for each case
    do: http.request
    identity: anonymous
    with: { method: GET, path: /readyz }
    expect:
      equal: { $.status: 200, $.body.status: ok }
      length: 3
    columns: [case]
    rows:
      - [a]
SPEC
	;;
bool)
	cat >>proctor/specs/health.yaml <<'SPEC' || exit 9
      - id: again
        do: http.request
        identity: anonymous
        with: { method: GET, path: /readyz }
        repeat: { times: true }
SPEC
	;;
text)
	cat >>proctor/specs/health.yaml <<'SPEC' || exit 9
      - id: true
        do: http.request
        identity: anonymous
        with: { method: GET, path: /readyz }
SPEC
	;;
cell)
	echo 'dimensions: dimensions.yaml' >>proctor/proctor.yaml || exit 9
	cat >proctor/dimensions.yaml <<'DIM' || exit 9
version: 1
dimensions:
  flags: [true, false]
  counts: [1, 2]
sets:
  pairs:
    columns: { flag: flags, count: counts }
DIM
	cat >>proctor/specs/health.yaml <<'SPEC' || exit 9
tables:
  - id: HLT-T01
    name: the health check answers for every flag and count
    do: http.request
    identity: anonymous
    with: { method: GET, path: /readyz, query: { flag: "${row.flag}", count: "${row.count}" } }
    expect:
      equal: { $.status: 200, $.body.status: ok }
    covers: pairs
    columns: [case, flag, count]
    rows:
      - [a, "true", 1]
      - [b, true, "2"]
      - [c, false, 1]
      - [d, false, 2]
SPEC
	;;
esac
proctor validate
