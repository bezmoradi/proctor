#!/bin/sh
unset POSIXLY_CORRECT
echo() (
	POSIXLY_CORRECT=1
	unset -f echo
	echo "$@"
)
set -u
export GIT_AUTHOR_NAME=selfcheck GIT_AUTHOR_EMAIL=selfcheck@example.invalid GIT_COMMITTER_NAME=selfcheck GIT_COMMITTER_EMAIL=selfcheck@example.invalid
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 PROCTOR_NO_UPDATE_CHECK=1
: "${tmp:?}"
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
export TMPDIR=$tmp/t
mkdir "$TMPDIR" || exit 9

repo() {
	r=$tmp/$1
	mkdir -p "$r/proctor/specs" "$r/proctor/env" || exit 9
	cd "$r" || exit 9
	git init -q -b main
	printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n' >proctor/manifest.yaml
	printf '#!/bin/sh\nprintf "environment: review\\n" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' >proctor/env/up.sh
	printf '#!/bin/sh\n' >proctor/env/down.sh
	chmod +x proctor/env/up.sh proctor/env/down.sh
}

commit() {
	git add -A && git commit -qm "$1" || exit 9
}

say() {
	label=$1
	want=$2
	shift 2
	"$@" >"$tmp/said" 2>&1
	code=$?
	found=$(sed "s#$tmp#TMP#g" "$tmp/said" | grep -oE "$want" | awk '!seen[$0]++' | head -n "${lines:-1}" | tr '\n' '|' | sed 's/\\x/\\&/g')
	echo "$label: exit $code: ${found%|}"
}

to_full_file() (
	exec >"$tmp/full"
	perl -e 'truncate STDOUT, 2 ** 31 and sysseek STDOUT, 0, 2 or die $!' || exit 9
	ulimit -f 2097152 || exit 9
	"$@"
)
