#!/bin/sh
set -eu
case "$1" in
show) printf '{"id": "w-17", "name": "widget", "items": 3, "tags": ["a", "b"], "ok": true, "note": null, "parts": [{"kind": "bolt", "n": 2}, {"kind": "nut", "n": 5}]}\n' ;;
broken) echo broken >&2 && exit 1 ;;
*) echo "unknown action $1" >&2 && exit 2 ;;
esac
