#!/bin/sh
input=$(cat)
[ "${PROCTOR_HOOK:-}" = off ] && exit 0
session=$(printf '%s\n' "$input" | sed -n 's/.*"session_id"[[:space:]]*:[[:space:]]*"\([A-Za-z0-9_-]*\)".*/\1/p' | head -n 1)
state=${CLAUDE_PLUGIN_DATA:-${TMPDIR:-/tmp}}/proctor-weakenings
last=$state/${session:-none}
if printf '%s\n' "$input" | grep -q '"hook_event_name"[[:space:]]*:[[:space:]]*"SessionStart"'; then
	rm -f "$last"
	exit 0
fi
group_over=20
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
		from=$(git merge-base "$base" HEAD 2>/dev/null)
		if [ -n "$from" ] && ! grep -q '^protected_paths:' "$config"; then
			set -- "$(dirname "$config")" .github CODEOWNERS docs/CODEOWNERS
			git diff --quiet "$from" -- "$@" 2>/dev/null && [ -z "$(git ls-files -o --exclude-standard -- "$@" 2>/dev/null)" ] && exit 0
		fi
		behind=$(git rev-list --count "HEAD..$base" 2>/dev/null || echo 0)
		at="the checkout $top"
		[ "$behind" -eq 0 ] || at="$at, which is $behind commit(s) behind $base,"
		out="Proctor's weakening check of $at against $base didn't run (proctor diff exit $code): $(printf '%s\n' "$out" | head -n 1)"
	else
		heading="Proctor compared the working tree with $base:"
	fi
fi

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
	if [ "$(printf '%s\n' "$new" | grep -c '^PROCTOR WEAKENING: ')" -gt "$group_over" ]; then
		printf '%s\n' "$new" | grep -v '^PROCTOR WEAKENING: '
		printf '%s\n' "$new" | awk -v all="$all" '
/^PROCTOR WEAKENING: / {
	rest = substr($0, length("PROCTOR WEAKENING: ") + 1)
	at = index(rest, ": ")
	kind = at ? substr(rest, at + 2) : ""
	if (match(kind, /^[a-z][a-z0-9]*_[a-z0-9_]*(: | \()/)) {
		k = substr(kind, 1, RLENGTH - 2)
		if (!(k in n)) order[++m] = k
		n[k]++
	} else other[++o] = $0
}
END {
	for (i = 2; i <= m; i++) {
		k = order[i]
		for (j = i - 1; j > 0 && (n[order[j]] < n[k] || (n[order[j]] == n[k] && order[j] > k)); j--) order[j + 1] = order[j]
		order[j + 1] = k
	}
	for (i = 1; i <= m; i++) printf "PROCTOR WEAKENING KIND: %s: %d new line(s), counted instead of listed; %s lists each.\n", order[i], n[order[i]], all
	for (i = 1; i <= o; i++) print other[i]
}'
	elif [ -n "$new" ]; then
		printf '%s\n' "$new"
	fi
	printf '%s\n' "$out" | grep '^PROCTOR: '
	[ "$held" -eq 0 ] || printf '%s more line(s) of this check, shown earlier in this session, still hold; %s lists every change.\n' "$held" "$all"
	[ "$gone" -eq 0 ] || printf '%s line(s) shown earlier in this session no longer appear.\n' "$gone"
)
fi

text=$(printf '%s\n' "$out" | tr '\t' ' ' | tr -d '\000-\010\013-\037' | sed 's/\\/\\\\/g; s/"/\\"/g' | awk 'NR > 1 { printf "\\n" } { printf "%s", $0 }')
printf '{"hookSpecificOutput":{"hookEventName":"Stop","additionalContext":"%s"}}\n' "$text"
exit 0
