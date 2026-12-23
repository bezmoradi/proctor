#!/bin/sh
exec python3 proctor/environments/selfcheck/review/examples.py "${1:-.}/examples/driver-python/proctor/drivers/status/driver.py" "${1:-.}/examples/github/app.py" 2>&1
