#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/skill/lib.sh
mkdir -p "$tmp/plain" "$tmp/repo/src/deep"
cd "$tmp/plain" || exit 9
install --project
find "$tmp/plain" "$HOME" -mindepth 1
git init -q "$tmp/repo"
cd "$tmp/repo/src/deep" || exit 9
install --project
files "$tmp/repo/.agents"
grep -o 'written by .proctor skill install --project.' "$tmp/repo/.agents/skills/working-with-proctor/SKILL.md"
find "$HOME" -mindepth 1
echo mine >>"$tmp/repo/.agents/skills/working-with-proctor/SKILL.md"
install --project
install --project --replace
mv "$tmp/repo/.agents/skills" "$tmp/outside"
ln -s "$tmp/outside" "$tmp/repo/.agents/skills"
install --project
rm "$tmp/repo/.agents/skills"
rmdir "$tmp/repo/.agents"
ln -s "$tmp/outside" "$tmp/repo/.agents"
install --project --replace
