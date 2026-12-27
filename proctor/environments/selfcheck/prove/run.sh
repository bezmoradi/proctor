#!/bin/sh
export share="${2:-1/1}"
exec sh "proctor/environments/selfcheck/prove/$1.sh"
