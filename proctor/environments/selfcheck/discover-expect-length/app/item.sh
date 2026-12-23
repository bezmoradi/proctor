#!/bin/sh
set -eu
case "$1" in
show) printf '{"items": 0, "balance": -2, "parts": 5, "grade": "a", "tags": []}\n' ;;
*) echo "unknown action $1" >&2 && exit 2 ;;
esac
