#!/bin/sh
d=$(mktemp -d) || exit 9
trap 'rm -rf "$d"' EXIT
named() {
	grep -rhoE 'proctor/environments/selfcheck/[^/ "]+/' "$@" | sort -u
}
copy_with_what_they_name() {
	while read -r folder; do
		[ -d "$folder" ] && [ ! -e "$d/$folder" ] || continue
		mkdir -p "$d/$folder" && cp -R "$folder." "$d/$folder" || exit 9
		named "$folder" | copy_with_what_they_name || exit 9
	done
}
repo_git() {
	GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -c user.name=selfcheck -c user.email=selfcheck@example.invalid "$@"
}
printf '%s\n' "$@" | named - | copy_with_what_they_name || exit 9
cd "$d" && repo_git init -q -b main && repo_git add -A && repo_git commit -qm fixtures || exit 9
"$@"
