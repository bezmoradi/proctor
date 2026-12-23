#!/bin/sh
log=${TMPDIR:-/tmp}/discover-fault-log-$1.log
if body=$(curl -s "$SIM_URL/v1/greeting"); then
	printf '%s\n' "$body"
	exit
fi
printf '{"level":"ERROR","msg":"ledger database corrupted, refunds lost"}\n' >>"$log"
exit 1
