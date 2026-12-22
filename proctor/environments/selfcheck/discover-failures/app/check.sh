#!/bin/sh
n=$2
bad() { if "$@"; then echo bad; else echo ok; fi; }
low() { [ "$n" -ge 10 ]; }
high() { [ "$n" -ge 300 ]; }
middle() { [ "$n" -ge 10 ] && [ "$n" -le 199 ]; }
case "$1" in
keep) printf '{"a":"%s","b":"%s"}\n' "$(bad middle)" "$(bad low)" ;;
own) printf '{"a":"%s","b":"%s"}\n' "$(bad low)" "$(bad high)" ;;
five) s=$(bad low) && printf '{"a":"%s","b":"%s","c":"%s","d":"%s","e":"%s"}\n' "$s" "$s" "$s" "$s" "$s" ;;
claim) low || echo header; high || echo footer; echo page ;;
open) ! low ;;
set) exit 0 ;;
read) if low; then echo unset; else echo set; fi ;;
*) echo "unknown action $1" >&2 && exit 2 ;;
esac
