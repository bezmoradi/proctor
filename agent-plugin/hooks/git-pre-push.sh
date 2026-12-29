#!/bin/sh
[ "${PROCTOR_HOOK:-}" = off ] && exit 0
top=$(git rev-parse --show-toplevel 2>/dev/null) || exit 0
cd "$top" || exit 0
config=${PROCTOR_CONFIG:-proctor/proctor.yaml}
if [ ! -f "$config" ]; then
	[ -n "${PROCTOR_CONFIG:-}" ] && echo "proctor: the weakening check didn't run: PROCTOR_CONFIG names $config, which isn't a file in $top" >&2
	exit 0
fi
if ! command -v proctor >/dev/null 2>&1; then
	echo "proctor: the weakening check didn't run: the repository has $config, but there is no proctor on PATH" >&2
	exit 0
fi
base=${PROCTOR_BASE:-$(git config --get proctor.base 2>/dev/null)}
[ -n "$base" ] || base=$(git symbolic-ref -q --short refs/remotes/origin/HEAD 2>/dev/null) || base=main

while read -r local_ref local_oid _ _; do
	case $local_ref in refs/tags/*) continue ;; esac
	case $local_oid in *[!0]*) ;; *) continue ;; esac
	if ! merge=$(git merge-base "$base" "$local_oid" </dev/null 2>/dev/null); then
		echo "proctor: skipped the weakening check of $local_ref: no merge base with $base; set PROCTOR_BASE or git config proctor.base" >&2
		continue
	fi
	out=$(PROCTOR_NO_UPDATE_CHECK=1 proctor diff -c "$config" --base "$merge" --head "$local_oid" --brief </dev/null 2>&1)
	code=$?
	if [ "$code" -ne 0 ]; then
		echo "proctor: the weakening check of $local_ref didn't run (proctor diff exit $code): $(printf '%s\n' "$out" | head -n 1)" >&2
	elif [ -n "$out" ]; then
		printf 'proctor: %s against %s\n%s\n' "$local_ref" "$base" "$out" >&2
	fi
done
exit 0
