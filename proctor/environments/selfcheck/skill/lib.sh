#!/bin/sh
: "${tmp:?}"
tmp=$(cd "$tmp" && pwd -P)
trap 'chmod -R u+rwx "$tmp"; rm -rf "$tmp"' EXIT
export HOME="$tmp/home" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 PROCTOR_NO_UPDATE_CHECK=1
agents=$HOME/.agents
skill=$agents/skills/working-with-proctor
version=$(proctor version 2>/dev/null) || exit 9
mkdir "$HOME" || exit 9

if command -v sha256sum >/dev/null 2>&1; then
	sum() { sha256sum "$1" | cut -d' ' -f1; }
else
	sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

shown() {
	sed "s#$tmp#TMP#g; s#$version#VERSION#g; /^This is a development build/d"
}

install() {
	proctor skill install "$@" >"$tmp/out" 2>&1
	code=$?
	echo "install${*:+ $*}: exit $code"
	shown <"$tmp/out" | sed 's/^/  /'
}

files() {
	(cd "$1" && find . -type f | sed 's/^/  /' | LC_ALL=C sort)
}

state() {
	(cd "$agents" && find . ! -type d -exec ls -ln {} + && find . -type f -exec cat {} +) >"$tmp/state.$1" 2>&1
}

unchanged() {
	state after
	if cmp -s "$tmp/state.before" "$tmp/state.after"; then echo "  nothing changed on disk"; else echo "  CHANGED on disk"; fi
}

release() {
	rm -rf "$skill"
	mkdir -p "$skill/references" || exit 9
	echo "the skill of $1" >"$skill/SKILL.md"
	echo "retired" >"$skill/references/retired.md"
	printf '{"version":"%s","files":{"SKILL.md":"%s","references/retired.md":"%s"}}\n' "$1" "$(sum "$skill/SKILL.md")" "$(sum "$skill/references/retired.md")" >"$skill/.proctor-skill.json"
}
