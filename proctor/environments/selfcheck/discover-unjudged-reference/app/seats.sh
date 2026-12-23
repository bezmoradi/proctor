#!/bin/sh
case $1 in
hall) if [ "$2" -le "${LIMIT:-20}" ]; then echo '{"last":40}'; else echo '{"last":"closed"}'; fi ;;
seat) echo "{\"seat\":$2}" ;;
*) echo "unknown action $1" >&2 && exit 2 ;;
esac
