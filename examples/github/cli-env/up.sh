#!/bin/sh
set -eu
binding=$PROCTOR_INSTANCE_DIR/binding.yaml
fail() {
	echo "up: $*" >&2
	exit 1
}
if [ -z "${CLI_SANDBOX:-}" ]; then
	for name in CLI_IMAGE CLI_TOOL CLI_PROGRAM CLI_BUILT CLI_WORK; do
		eval "value=\${$name:-}"
		[ -z "$value" ] || fail "$name is set without CLI_SANDBOX; the verify job passes all six, and a local run none"
	done
	printf 'environment: local\n' >"$binding"
	exit 0
fi
for name in CLI_SANDBOX CLI_IMAGE CLI_TOOL CLI_PROGRAM CLI_BUILT CLI_WORK PROCTOR_CHECKOUT PROCTOR_INSTANCE_NAME; do
	eval "value=\${$name:-}"
	[ -n "$value" ] || fail "$name isn't set; the verify job passes CLI_SANDBOX, CLI_IMAGE, CLI_TOOL, CLI_PROGRAM, CLI_BUILT and CLI_WORK, and Proctor sets PROCTOR_CHECKOUT"
	case $value in
	*[!A-Za-z0-9/._:@-]*) fail "$name holds a character the binding can't hold: $value" ;;
	esac
done
umask 077
work=$CLI_WORK/$PROCTOR_INSTANCE_NAME
mkdir -p "$work"
{
	printf 'environment: github-actions\n'
	printf 'programs:\n  %s: { path: "%s", built_sha256: "%s" }\n' "$CLI_TOOL" "$CLI_PROGRAM" "$CLI_BUILT"
	printf 'drivers:\n  cli:\n    wrapper: ["%s", --image, "%s", --ro, "%s", --ro, "%s", --rw, "%s", --]\n' \
		"$CLI_SANDBOX" "$CLI_IMAGE" "$PROCTOR_CHECKOUT" "${CLI_PROGRAM%/*}" "$work"
} >"$binding"
