#!/bin/sh
set -eu
binding=$PROCTOR_INSTANCE_DIR/binding.yaml
mkdir "$PROCTOR_INSTANCE_DIR/tmp" "$PROCTOR_INSTANCE_DIR/home"
for entry in "$HOME"/* "$HOME"/.[!.]* "$HOME"/..?*; do
	[ -e "$entry" ] && [ "${entry##*/}" != .proctor ] || continue
	ln -s "$entry" "$PROCTOR_INSTANCE_DIR/home/"
done
fail() {
	echo "up: $*" >&2
	exit 1
}
if [ -z "${PROCTOR_SELF_SANDBOX:-}" ]; then
	for name in PROCTOR_SELF_IMAGE PROCTOR_SELF_BUILT PROCTOR_SELF_PROGRAMS PROCTOR_SELF_WORK; do
		eval "value=\${$name:-}"
		[ -z "$value" ] || fail "$name is set without PROCTOR_SELF_SANDBOX; the verify job passes all five, and a local run none"
	done
	ln -s "$PROCTOR_SHARED_DIR/go-build" "$PROCTOR_INSTANCE_DIR/go-build"
	cat >"$binding" <<'YAML'
environment: local
drivers:
  cli:
    PROCTOR_NO_UPDATE_CHECK_env: PROCTOR_NO_UPDATE_CHECK
YAML
	exit 0
fi
for name in PROCTOR_SELF_SANDBOX PROCTOR_SELF_IMAGE PROCTOR_SELF_BUILT PROCTOR_SELF_PROGRAMS PROCTOR_SELF_WORK PROCTOR_CHECKOUT; do
	eval "value=\${$name:-}"
	[ -n "$value" ] || fail "$name isn't set; the verify job passes PROCTOR_SELF_SANDBOX, PROCTOR_SELF_IMAGE, PROCTOR_SELF_BUILT, PROCTOR_SELF_PROGRAMS and PROCTOR_SELF_WORK, and Proctor sets PROCTOR_CHECKOUT"
	case $value in
	*[!A-Za-z0-9/._:-]*) fail "$name holds a character the binding can't hold: $value" ;;
	esac
done
umask 077
work="$PROCTOR_SELF_WORK/$PROCTOR_INSTANCE"
mkdir "$work"
{
	printf 'environment: github-actions\n'
	printf 'drivers:\n  cli:\n    PROCTOR_NO_UPDATE_CHECK_env: PROCTOR_NO_UPDATE_CHECK\n'
	printf '    wrapper: ["%s", --image, "%s", --ro, "%s", --ro, "%s", --rw, "%s", --env, PROCTOR_NO_UPDATE_CHECK, --env, SELFCHECK_BINDING, --env, SELFCHECK_ENV_FILE, --memory, 3g, --]\n' \
		"$PROCTOR_SELF_SANDBOX" "$PROCTOR_SELF_IMAGE" "$PROCTOR_CHECKOUT" "$PROCTOR_SELF_PROGRAMS" "$work"
	printf 'image: { built_digest: "%s", running_digest: "%s" }\n' "$PROCTOR_SELF_BUILT" "$PROCTOR_SELF_IMAGE"
} >"$binding"
