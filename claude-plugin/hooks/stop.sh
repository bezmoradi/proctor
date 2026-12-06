#!/bin/sh
input=$(cat)
[ "${PROCTOR_HOOK:-}" = off ] && exit 0
cd "${CLAUDE_PROJECT_DIR:-.}" 2>/dev/null || exit 0
top=$(git rev-parse --show-toplevel 2>/dev/null) || exit 0
cd "$top" || exit 0
config=${PROCTOR_CONFIG:-proctor/proctor.yaml}
base=${PROCTOR_BASE:-$(git config --get proctor.base 2>/dev/null)}
[ -n "$base" ] || base=$(git symbolic-ref -q --short refs/remotes/origin/HEAD 2>/dev/null) || base=main

if [ ! -f "$config" ]; then
	[ -n "${PROCTOR_CONFIG:-}" ] || exit 0
	out="Proctor's weakening check of the working tree didn't run: PROCTOR_CONFIG names $config, which isn't a file in $top"
elif ! command -v proctor >/dev/null 2>&1; then
	out="Proctor's weakening check of the working tree didn't run: the repository has $config, but there is no proctor on the PATH Claude Code's hooks get"
else
	out=$(PROCTOR_NO_UPDATE_CHECK=1 proctor diff -c "$config" --base "$base" --working-tree --brief 2>&1)
	code=$?
	if [ "$code" -ne 0 ]; then
		out="Proctor's weakening check of the working tree against $base didn't run (proctor diff exit $code): $(printf '%s\n' "$out" | head -n 1)"
	elif [ -n "$out" ]; then
		out=$(printf 'Proctor compared the working tree with %s:\n%s' "$base" "$out")
	fi
fi

session=$(printf '%s\n' "$input" | sed -n 's/.*"session_id"[[:space:]]*:[[:space:]]*"\([A-Za-z0-9_-]*\)".*/\1/p' | head -n 1)
state=${CLAUDE_PLUGIN_DATA:-${TMPDIR:-/tmp}}/proctor-stop-hook
last=$state/${session:-none}
if [ -z "$out" ]; then
	rm -f "$last"
	exit 0
fi
sum=$(printf '%s\n' "$out" | cksum)
[ -f "$last" ] && [ "$(cat "$last" 2>/dev/null)" = "$sum" ] && exit 0
mkdir -p "$state" 2>/dev/null && printf '%s\n' "$sum" >"$last" 2>/dev/null

text=$(printf '%s\n' "$out" | tr '\t' ' ' | tr -d '\000-\010\013-\037' | sed 's/\\/\\\\/g; s/"/\\"/g' | awk 'NR > 1 { printf "\\n" } { printf "%s", $0 }')
printf '{"hookSpecificOutput":{"hookEventName":"Stop","additionalContext":"%s"}}\n' "$text"
exit 0
