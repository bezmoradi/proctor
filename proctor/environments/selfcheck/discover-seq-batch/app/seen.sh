#!/bin/sh
grep -c -x -F -e "$1" "${TMPDIR:?}/selfcheck-marks" || true
