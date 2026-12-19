#!/bin/sh
if body=$(curl -fsS "$SIM_URL/v1/greeting" 2>/dev/null); then
	printf '%s\n' "$body"
else
	echo "greeting unavailable"
fi
