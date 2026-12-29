#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/skill/lib.sh
install
mv "$skill" "$tmp/elsewhere"
ln -s "$tmp/elsewhere" "$skill"
state before
install
install --replace
unchanged
rm "$skill"
mv "$tmp/elsewhere" "$skill"
mv "$skill/SKILL.md" "$tmp/mine.md"
ln -s "$tmp/mine.md" "$skill/SKILL.md"
state before
install
install --replace
unchanged
rm -rf "$agents"
mkdir -p "$tmp/dotfiles/skills" "$agents"
ln -s "$tmp/dotfiles/skills" "$agents/skills"
install
files "$tmp/dotfiles"
