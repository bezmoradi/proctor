#!/bin/sh
tmp=$(mktemp -d) || exit 9
trap 'rm -rf "$tmp"' EXIT
python3 -B proctor/environments/selfcheck/reported-drivers/refused.py "$tmp"
