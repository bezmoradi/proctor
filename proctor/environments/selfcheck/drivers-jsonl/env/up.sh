#!/bin/sh
set -eu
mkdir -p "$PROCTOR_INSTANCE_DIR/work"
printf 'environment: jsonl\ndrivers:\n  files:\n    roots: { work: "%s/work" }\n' "$PROCTOR_INSTANCE_DIR" > "$PROCTOR_INSTANCE_DIR/binding.yaml"
