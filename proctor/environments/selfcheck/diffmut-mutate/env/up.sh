#!/bin/sh
set -eu
[ "$PROCTOR_MUTANT" != M-05 ] || exit 1
printf 'environment: diffmut-mutate\ndrivers:\n  cli: { WORD_env: HOME }\n' > "$PROCTOR_INSTANCE_DIR/binding.yaml"
if [ "$PROCTOR_MUTANT" = M-08 ]; then
	printf 'not a variable\n' >> "$PROCTOR_ENV_FILE"
else
	printf 'HOME=ready\n' >> "$PROCTOR_ENV_FILE"
fi
