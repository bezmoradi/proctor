#!/bin/sh
set -eu
case "$1" in
show) cat proctor/environments/selfcheck/discover-expect-patterns/app/order.json ;;
*) echo "unknown action $1" >&2 && exit 2 ;;
esac
