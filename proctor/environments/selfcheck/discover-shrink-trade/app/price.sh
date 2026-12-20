#!/bin/sh
total=$(($1 * $2))
if [ "$total" -ge 2147483648 ]; then
	total=$((total - 4294967296))
fi
echo "{\"total\": $total}"
