#!/bin/sh
if [ "$IMPL" = x7trunc ]; then
	printf '%.10s\n' "$1" | tr a-z A-Z
else
	printf '%s\n' "$1" | tr a-z A-Z
fi
