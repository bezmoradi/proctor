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
	if [ -r "$f" ]; then
		printf './%s\n' "$f"
	else
		printf "%s: can't be read, so nothing in it was checked\n" "$f" >&3
	fi
done <"$tmp/list" >"$tmp/files" 3>"$tmp/unread"

search() {
	xargs sh -c 'grep "$@"; [ "$?" -lt 2 ]' sh "$@" <"$tmp/files" || exit 1
}

xargs wc -c <"$tmp/files" >"$tmp/sizes" || exit 1
search -Il "$(printf '\r')" >"$tmp/crlf"
search -InHE '^(<<<<<<< |>>>>>>> |=======$)' >"$tmp/markers"
{
	cat "$tmp/unread"
	awk -v limit="$limit" '$1 > limit && sub(/^\.\//, "", $2) { printf "%s: %s bytes, over 512 KiB\n", $2, $1 }' "$tmp/sizes"
	sed 's|^\./||; s|$|: CRLF line endings|' "$tmp/crlf"
	sed 's|^\./||; s|$|: a merge conflict marker|' "$tmp/markers"
} >"$tmp/problems"

tr '[:upper:]' '[:lower:]' <"$tmp/list" | sort | uniq -d | sed 's|$|: two paths differ only by case|' >>"$tmp/problems"

if [ -s "$tmp/problems" ]; then
	cat "$tmp/problems"
	exit 1
fi
echo "Files: none over 512 KiB, no CRLF, no conflict markers, no paths differing only by case, none a check could misread and no CLAUDE.md."
