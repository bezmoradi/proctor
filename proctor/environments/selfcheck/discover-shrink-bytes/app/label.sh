#!/bin/sh
cut=$(printf %s "$1" | tail -c +13 | head -c 1 | LC_ALL=C tr -d '\200-\277' | wc -c | tr -d ' ')
over=$(printf %s "$1" | tail -c +13 | head -c 1 | wc -c | tr -d ' ')
if [ "$over" -eq 1 ] && [ "$cut" -eq 0 ]; then
	echo "refused: the first 12 bytes end inside a character" >&2
	exit 1
fi
echo shown
