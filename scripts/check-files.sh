#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 1
limit=524288
tmp=$(mktemp -d "${TMPDIR:-/tmp}/check-files.XXXXXX") || exit 1
trap 'rm -rf "$tmp"' EXIT

git -c core.quotePath=false ls-files -z --cached --others --exclude-standard >"$tmp/z" || exit 1
tr '\n\0' '?\n' <"$tmp/z" >"$tmp/list"
[ -s "$tmp/list" ] || {
	echo "scripts/check-files.sh: git lists no files"
	exit 1
}

if LC_ALL=C grep -vE '^[A-Za-z0-9._][A-Za-z0-9._/-]*$' "$tmp/list"; then
	echo "scripts/check-files.sh: rename the paths above: a check could read one as an option or a pattern, so a path holds only letters, digits, dots, hyphens, underscores and slashes, and doesn't start with a hyphen"
	exit 1
fi

if grep -iE '(^|/)claude\.md$' "$tmp/list"; then
	echo "scripts/check-files.sh: put the rules of the files above in the AGENTS.md of the same folder, which every coding agent can read, and delete them"
	exit 1
fi

while IFS= read -r f; do
	[ -f "$f" ] || continue
	size=$(wc -c <"$f" | tr -d ' ')
	[ "$size" -gt "$limit" ] && printf '%s: %s bytes, over 512 KiB\n' "$f" "$size"
	grep -Iq . "$f" 2>/dev/null || continue
	grep -Il "$(printf '\r')" "$f" >/dev/null 2>&1 && printf '%s: CRLF line endings\n' "$f"
	grep -InE '^(<<<<<<< |>>>>>>> |=======$)' "$f" 2>/dev/null | sed "s|^|$f:|; s|$|: a merge conflict marker|"
done <"$tmp/list" >"$tmp/problems"

tr '[:upper:]' '[:lower:]' <"$tmp/list" | sort | uniq -d | sed 's|$|: two paths differ only by case|' >>"$tmp/problems"

if [ -s "$tmp/problems" ]; then
	cat "$tmp/problems"
	exit 1
fi
echo "Files: none over 512 KiB, no CRLF, no conflict markers, no paths differing only by case, none a check could misread and no CLAUDE.md."
