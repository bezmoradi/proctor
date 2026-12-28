#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 2
[ $# = 0 ] || {
	echo "usage: scripts/check-race.sh" >&2
	exit 2
}
instances=SELF-019,SELF-029,RPR-009,DSC-035,RPR-014,RPR-017,RPR-019
interrupts=RST-018,RST-021,RST-022,RST-023,RPR-012,RPC-010,REV-004,RPR-015,RPR-016,RPR-023,RPR-024,RPD-009
simulators=DRV-014,DRV-032,RPD-004,RPD-007
checks=CHK-001,CHK-004,DIF-001
prove=PRV-014,PRV-050,PRV-079
tmp=$(mktemp -d "${TMPDIR:-/tmp}/check-race.XXXXXX") || exit 1
tmp=$(cd "$tmp" && pwd -P) || exit 1
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
export PATH="$tmp/bin:$PATH" PROCTOR_NO_UPDATE_CHECK=1
mkdir "$tmp/races" || exit 1
scripts/build.sh --race "$tmp/races/race" "$tmp/bin" || exit 1
sh scripts/place-z3.sh "$tmp/bin" || exit 1
proctor run --instances 2 --only "$instances,$interrupts,$simulators,$checks,$prove"
code=$?
for found in "$tmp/races"/*; do
	[ -e "$found" ] || break
	cat "$found"
	code=1
	raced=1
done
[ -z "${raced:-}" ] || echo "check-race: Go's race detector found a data race in a program the scenarios ran; it is above"
exit "$code"
