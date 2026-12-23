#!/bin/sh
if [ -e "${TMPDIR:-/tmp}/discover-differential-state-$1" ]; then echo left; else echo clean; fi
