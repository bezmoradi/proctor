#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/turns.sh

changes='app_logs: { flush_wait: 10ms, approved: { fields: [item] } }
transcripts:
  scrub:
    - { name: duration, path: $.duration_ms, numbered: false }
    - { name: cpu_user, path: $.cpu_user_ms, numbered: false }
    - { name: cpu_system, path: $.cpu_system_ms, numbered: false }
    - { name: max_rss, path: $.max_rss_kib, numbered: false }'
keeps='transcript: true
    approved_log: true'
also_logs
turns kept abc -xyz
logged
commit base
result='^(PASS|FAIL|ERROR) +[A-Z]+|(transcript|log)_[a-z_]+|^RESULT: [A-Z]+'
lines=5
kept() {
	took "$2"
	rm -rf "$tmp/received"
	say "$1" "$result" proctor run --instances "$2" --received "$tmp/received"
	shown received said
}
kept first 1
mkdir -p proctor/approved/shows
cp "$tmp/received/shows/"SHOWS.* proctor/approved/shows/ || cat "$tmp/said"
kept one 1
kept two 2
