#!/bin/sh
body=$(curl -s "$SIM_URL/v1/greeting") || exit 1
printf '%s\n' "$body"
