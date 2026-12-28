#!/bin/sh
exec python3 -B "proctor/environments/selfcheck/driver-secrets/$1.py" 2>&1
