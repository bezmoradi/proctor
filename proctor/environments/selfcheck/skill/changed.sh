#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/skill/lib.sh
release 0.30.0
install
files "$skill"
release 0.30.0
echo mine >>"$skill/SKILL.md"
echo mine >"$skill/notes.md"
rm "$skill/references/retired.md"
state before
install
unchanged
install --replace
files "$skill"
install
echo mine >"$skill/references/mine.md"
state before
install
unchanged
rm "$skill/references/mine.md" "$skill/.proctor-skill.json"
state before
install
unchanged
echo '{"version": 7}' >"$skill/.proctor-skill.json"
rm -r "$skill/references"
state before
install
unchanged
rm "$skill/SKILL.md" "$skill/.proctor-skill.json"
install
rm -rf "$skill"
echo mine >"$skill"
state before
install --replace
unchanged
