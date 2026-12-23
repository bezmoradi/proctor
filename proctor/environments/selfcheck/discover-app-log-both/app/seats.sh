#!/bin/sh
set -eu
s=${TMPDIR:-/tmp}/discover-app-log-both-$1
log() { printf '{"time":"%s","level":"%s","msg":"%s","request":"%s"}\n' "$(date +%Y-%m-%dT%H:%M:%S)" "$1" "$2" "$$" >>"$s/app.log"; }
case $3 in
22)
	log ERROR "no row for seat $3"
	echo "sold nothing"
	exit 0
	;;
24) log ERROR "receipt for seat $3 lost" ;;
esac
echo "sold $3"
