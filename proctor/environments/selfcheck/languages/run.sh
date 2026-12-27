#!/bin/sh
export share="${2:-1/1}"
exec sh "proctor/environments/selfcheck/languages/$1.sh"
