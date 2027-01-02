#!/bin/sh
tmp=$(mktemp -d) || exit 9
trap 'rm -rf "$tmp"' EXIT
PYTHONPATH=proctor/environments/selfcheck/driver-secrets python3 -B proctor/environments/selfcheck/reported-drivers/untrusted.py "$tmp"
