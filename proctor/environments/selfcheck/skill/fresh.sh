#!/bin/sh
top=$PWD
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/skill/lib.sh
install
files "$agents"
for f in SKILL.md references/drivers.md references/environment.md references/fakes.md references/proofs.md; do
	grep -q "\"$f\": \"$(sum "$skill/$f")\"" "$skill/.proctor-skill.json" || echo "$f: the record has another SHA-256"
done
grep -q "\"version\": \"$version\"" "$skill/.proctor-skill.json" || echo "the record has another version"
sed -n "/^## The skill of your release/,/^## Reading/p" "$skill/SKILL.md" | grep -o "This is the skill of Proctor $version, written by .proctor skill install.\. Before anything else, run .proctor version.\." | shown
cd "$skill" || exit 9
grep -oE '\]\([^)]+\)' -r --include='*.md' . | sed 's/^\([^:]*\):](\(.*\))$/\1 \2/' >"$tmp/links"
docs=0
own=0
while read -r file link; do
	target=${link%%#*}
	case $target in
	https://github.com/bezmoradi/proctor/blob/main/* | "https://github.com/bezmoradi/proctor/blob/v$version/"*)
		docs=$((docs + 1))
		page=${target#https://github.com/bezmoradi/proctor/blob/*/}
		[ -f "$top/$page" ] || echo "$file links to $page, which isn't in the repository"
		;;
	'') ;;
	*)
		own=$((own + 1))
		[ -f "$(dirname "$file")/$target" ] || echo "$file links to $target, which isn't there"
		;;
	esac
done <"$tmp/links"
[ "$docs" -gt 100 ] && [ "$own" -gt 5 ] && echo "every link leads to a file"
state before
install
unchanged
install --replace
unchanged
