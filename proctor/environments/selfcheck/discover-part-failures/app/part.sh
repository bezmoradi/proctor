#!/bin/sh
a=ok b=ok
case "$1" in
front) a=bad ;;
back) b=bad ;;
both) a=bad b=bad ;;
esac
printf '{"a":"%s","b":"%s"}\n' "$a" "$b"
