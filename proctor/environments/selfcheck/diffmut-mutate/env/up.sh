#!/bin/sh
set -eu
[ "$PROCTOR_MUTANT" != M-05 ] || exit 1
d="/tmp/diffmut-mutate-$PROCTOR_INSTANCE_NAME"
mkdir -p "$d"
printf 'environment: diffmut-mutate\ndrivers:\n  cli: { WORD_env: HOME }\n' > "$d/binding.yaml"
if [ "$PROCTOR_MUTANT" = M-08 ]; then
	printf 'not a variable\n' >> "$PROCTOR_ENV_FILE"
else
	printf 'HOME=ready\n' >> "$PROCTOR_ENV_FILE"
fi
