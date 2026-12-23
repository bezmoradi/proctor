#!/bin/sh
outcome=created
items='[]'
if [ "$1" -ge 40 ]; then
	outcome="refused: the database is down"
	items='[{"state":"held"}]'
elif [ "$1" -ge 20 ]; then
	outcome="refused: the size is taken"
fi
printf '{"outcome":"%s","terms":"%0150d%s","items":%s}\n' "$outcome" 7 "$outcome" "$items"
