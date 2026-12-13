#!/bin/sh
input=$(cat)
[ "${PROCTOR_HOOK:-}" = off ] && exit 0
cd "${CLAUDE_PROJECT_DIR:-.}" 2>/dev/null || exit 0
top=$(git rev-parse --show-toplevel 2>/dev/null) || exit 0
cd "$top" || exit 0
config=${PROCTOR_CONFIG:-proctor/proctor.yaml}
base=${PROCTOR_BASE:-$(git config --get proctor.base 2>/dev/null)}
[ -n "$base" ] || base=$(git symbolic-ref -q --short refs/remotes/origin/HEAD 2>/dev/null) || base=main
all="proctor diff -c $config --base $base --working-tree"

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
	else
		heading="Proctor compared the working tree with $base:"
	fi
fi

session=$(printf '%s\n' "$input" | sed -n 's/.*"session_id"[[:space:]]*:[[:space:]]*"\([A-Za-z0-9_-]*\)".*/\1/p' | head -n 1)
state=${CLAUDE_PLUGIN_DATA:-${TMPDIR:-/tmp}}/proctor-stop-hook
last=$state/${session:-none}
if [ -z "${heading:-}" ]; then
	[ "$(cat "$last.err" 2>/dev/null)" != "$out" ] || exit 0
	mkdir -p "$state" 2>/dev/null && printf '%s\n' "$out" >"$last.err" 2>/dev/null
elif [ -z "$out" ]; then
	rm -f "$last.err"
	[ -s "$last" ] || exit 0
	rm -f "$last"
	out="$heading no protected change, weakening or note remains."
else
	rm -f "$last.err"
keys='function key(l) {
	if (l ~ /^PROCTOR: /) { sub(/ \(merge base [0-9a-f]+\)/, "", l); return l }
	if (l ~ /^PROCTOR NOTE: / && match(l, /: (detects_proctor|unprotected_environment_file): /)) return substr(l, 1, RSTART + RLENGTH - 1)
	return l
}
BEGIN { while ((getline l < seen) > 0) shown[l] = 1 }'
read -r changed held gone <<EOF
$(printf '%s\n' "$out" | awk -v seen="$last" "$keys"'
{ k = key($0); now[k] = 1; if (k ~ /^PROCTOR: /) counted = 1; if (!(k in shown)) changed = 1; else if ($0 !~ /^PROCTOR: /) held++ }
END {
	for (k in shown) if (k ~ /^PROCTOR: /) { if (!counted) gone++ } else if (!(k in now)) gone++
	print changed + 0, held + 0, gone + 0
}')
EOF
new=$(printf '%s\n' "$out" | awk -v seen="$last" "$keys"' !/^PROCTOR: / && !(key($0) in shown) { print }')
mkdir -p "$state" 2>/dev/null && printf '%s\n' "$out" | awk -v seen=/dev/null "$keys"' { print key($0) }' >"$last.$$" 2>/dev/null && mv -f "$last.$$" "$last" 2>/dev/null
[ "$changed" -eq 1 ] || [ "$gone" -gt 0 ] || exit 0
out=$(
	[ -z "${heading:-}" ] || printf '%s\n' "$heading"
	[ -z "$new" ] || printf '%s\n' "$new"
	printf '%s\n' "$out" | grep '^PROCTOR: '
	[ "$held" -eq 0 ] || printf '%s more line(s) of this check, shown earlier in this session, still hold; %s lists every change.\n' "$held" "$all"
	[ "$gone" -eq 0 ] || printf '%s line(s) shown earlier in this session no longer appear.\n' "$gone"
)
fi

text=$(printf '%s\n' "$out" | tr '\t' ' ' | tr -d '\000-\010\013-\037' | sed 's/\\/\\\\/g; s/"/\\"/g' | awk 'NR > 1 { printf "\\n" } { printf "%s", $0 }')
printf '{"hookSpecificOutput":{"hookEventName":"Stop","additionalContext":"%s"}}\n' "$text"
exit 0
