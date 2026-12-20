#!/bin/sh
printf '%s\n' "${1#cleanup-}" >>"${TMPDIR:?}/selfcheck-marks"
