#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/skill/lib.sh
mkdir "$agents"
chmod 500 "$agents"
install
chmod 700 "$agents"
mkdir "$agents/skills"
chmod 500 "$agents/skills"
install
chmod 700 "$agents/skills"
(
	ulimit -f 8
	install
)
find "$agents" -mindepth 1 | shown
release 0.30.0
state before
chmod 500 "$agents/skills"
install
chmod 700 "$agents/skills"
unchanged
chmod 500 "$agents"
install
chmod 700 "$agents"
unchanged
(
	ulimit -f 8
	install
)
unchanged
chmod 000 "$skill/SKILL.md"
install
chmod 600 "$skill/SKILL.md"
