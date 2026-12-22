#!/bin/sh
set -u
export GIT_AUTHOR_NAME=selfcheck GIT_AUTHOR_EMAIL=selfcheck@example.invalid GIT_COMMITTER_NAME=selfcheck GIT_COMMITTER_EMAIL=selfcheck@example.invalid
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
tmp=$(mktemp -d) || exit 9
tmp=$(cd "$tmp" && pwd -P) || exit 9
trap 'rm -rf "$tmp"' EXIT
u=$tmp/u
r=$tmp/r
for d in "$u" "$r"; do
	mkdir "$d" || exit 9
	git -C "$d" init -q -b main || exit 9
	(cd "$d" && proctor init --project "round8-$(basename "$d")" >/dev/null) || exit 9
done
printf 'protected_paths: ["k2/", "a/b/", "q/ss.json"]\n' >>"$u/proctor/proctor.yaml" || exit 9
awk '{ print } /^    name: / && !done { print "    transcript: true"; done = 1 }' "$u/proctor/specs/health.yaml" >"$tmp/health.yaml" || exit 9
mv "$tmp/health.yaml" "$u/proctor/specs/health.yaml" || exit 9
printf '#!/bin/sh\nexit 1\n' >"$u/proctor/env/up.sh" || exit 9
for d in "$u" "$r"; do
	git -C "$d" add -A && git -C "$d" commit -qm one || exit 9
done
(cd "$u" && proctor validate >/dev/null 2>&1) || exit 9

written() {
	if [ -e "$1" ]; then echo yes; else echo no; fi
}

counted() {
	grep -c "$1" "$tmp/stderr"
}

say() {
	echo "$1" | sed "s|$tmp|@TMP@|g"
}

report() {
	proctor run --no-progress --only nosuch --report "$1" >/dev/null 2>"$tmp/stderr"
	code=$?
	say "report $1: exit $code written $(written "$1"): $(counted "$2")"
}

received() {
	proctor run --no-progress --received "$1" >"$tmp/stderr" 2>&1
	code=$?
	say "received $1: exit $code written $(written "$1"): $(counted "$2")"
}

tmpdir() {
	folder=$1
	message=$2
	shift 2
	TMPDIR=$folder proctor validate "$@" >/dev/null 2>"$tmp/stderr"
	code=$?
	say "TMPDIR $folder: exit $code: $(counted "$message")"
}

bare_checkout() {
	git clone -q --bare "$r" "$1" && git -C "$1" worktree add -q -b two two || exit 9
}

cd "$u" || exit 9
case $1 in
bare-checkout)
	b=$tmp/b.git
	bare_checkout "$b"
	mkdir "$b/two/tmp" || exit 9
	report "$b/two/r.json" 'a Git directory'
	received "$b/two/rcv" 'a Git directory'
	tmpdir "$b/two/tmp" 'a Git directory'
	report "$b/r.json" ', a Git directory, where Git keeps'
	report "$b/two/proctor/r.json" 'is inside the protected paths of proctor/proctor.yaml in the repository '
	bare_checkout "$r/proctor/b.git"
	report "$r/proctor/b.git/two/r.json" 'is inside the protected paths of proctor/proctor.yaml in the repository '
	cd "$b/two" || exit 9
	report "$b/two/own.json" 'a Git directory'
	;;
git-dir)
	mkdir "$tmp/plain" || exit 9
	git init -q --separate-git-dir "$tmp/sep" "$tmp/wt" && git -C "$tmp/wt" config core.worktree "$tmp/wt" || exit 9
	git init -q --bare "$tmp/broken.git" && git init -q --bare "$u/held.git" || exit 9
	for d in "$tmp/broken.git" "$u/held.git"; do
		echo '[broken' >"$d/config" || exit 9
	done
	rm "$tmp/sep/info/exclude" || exit 9
	report "$tmp/sep/r.json" ', a Git directory, where Git keeps'
	report "$tmp/sep/info/attributes" ', a Git directory, where Git keeps'
	received "$tmp/sep/rcv" ', a Git directory, where Git keeps'
	tmpdir "$tmp/sep" ', a Git directory, where Git keeps'
	untold="and Git couldn't tell whether that is a Git directory, .*bad config"
	report "$tmp/broken.git/r.json" "$untold"
	received "$tmp/broken.git/rcv" "$untold"
	tmpdir "$tmp/broken.git" "$untold"
	report "$u/held.git/r.json" "no report written to .*Git can't open the repository that holds it: .*bad config"
	report "$tmp/plain/r.json" 'Git directory'
	received "$tmp/plain/rcv" 'Git directory'
	tmpdir "$tmp/plain" 'Git directory'
	;;
tmpdir-config)
	git -C "$r" mv proctor suite && mkdir "$r/suite/t" "$r/t" || exit 9
	cd "$r" || exit 9
	tmpdir "$r/suite/t" 'is inside the protected paths of suite/proctor.yaml; .*: set TMPDIR to a folder outside them$' -c suite/proctor.yaml
	tmpdir "$r/t" 'TMPDIR' -c suite/proctor.yaml
	mkdir -p "$r/docs/t" "$r/sub" && git -C "$r" mv suite sub/proctor || exit 9
	printf 'protected_paths: ["docs/"]\n' >>"$r/sub/proctor/proctor.yaml" || exit 9
	cd sub || exit 9
	tmpdir "$r/docs/t" 'is inside the protected paths of sub/proctor/proctor.yaml; .*: set TMPDIR to a folder outside them$'
	tmpdir "$r/t" 'TMPDIR'
	;;
tmpdir-missing)
	: >"$tmp/file" || exit 9
	tmpdir "$tmp/none" "TMPDIR .*/none doesn't exist; set TMPDIR to a folder that exists\$"
	tmpdir "$tmp/file" "TMPDIR .*/file isn't a folder; set TMPDIR to a folder that exists\$"
	tmpdir "$tmp/file/in" "TMPDIR .*/file/in is inside a file, not a folder; set TMPDIR to a folder that exists\$"
	;;
one-reason)
	n=$r/proctor/n
	mkdir "$n" && git -C "$n" init -q -b main || exit 9
	(cd "$n" && proctor init --project round8-n >/dev/null) || exit 9
	echo '[' >"$n/proctor/proctor.yaml" || exit 9
	cd "$n" || exit 9
	report "$n/r.json" 'is inside the protected paths of proctor/proctor.yaml in the repository '
	echo "withheld: $(counted 'no report written to')"
	;;
ignorable)
	soft=$(printf '.git\302\255modules')
	joiner=$(printf '.git\342\201\240modules')
	grapheme=$(printf '.lfs\315\217config')
	variation=$(printf '.git\357\270\217attributes')
	for name in "$soft" "$joiner" "$grapheme" "$variation"; do
		report "$name" 'is inside the protected paths'
	done
	received "$tmp/$(printf '.g\302\255it')" ', a Git directory, where Git keeps'
	nbsp=$(printf '.git\302\240modules')
	number=$(printf '.git\330\200modules')
	for name in "$nbsp" "$number"; do
		report "$name" 'is inside the protected paths'
	done
	;;
folder-name)
	for name in .github .GitHub k2 proctor a q docs k; do
		proctor run --no-progress --only nosuch --report "$name" >/dev/null 2>"$tmp/stderr"
		code=$?
		if [ -f "$name" ]; then file=yes; else file=no; fi
		echo "$name: exit $code written $file: $(counted 'is inside the protected paths of proctor/proctor.yaml') $(counted 'would be a file in the place of a folder that holds protected paths of proctor/proctor.yaml')"
	done
	proctor validate >/dev/null 2>&1
	echo "validate: exit $?"
	;;
trailing-space)
	mv "$u" "$tmp/u " || exit 9
	cd "$tmp/u " || exit 9
	proctor validate >/dev/null 2>&1
	echo "validate: exit $?"
	;;
no-git)
	mkdir "$tmp/bin" && ln -s "$(command -v proctor)" "$tmp/bin/proctor" || exit 9
	(PATH=$tmp/bin && proctor diff --base-dir "$u" --head-dir "$u" >/dev/null 2>"$tmp/stderr")
	echo "folders: exit $?: $(counted .)"
	(PATH=$tmp/bin && proctor validate >/dev/null 2>"$tmp/stderr")
	echo "validate: exit $?: $(counted "git can't be run: .*; this command reads Git, so install it in a folder on PATH\$")"
	;;
tmpdir-unreadable)
	mkdir "$tmp/np" && chmod 0 "$tmp/np" || exit 9
	if [ -x "$tmp/np" ]; then
		tmpdir "$tmp/np" 'TMPDIR' | sed 's/^/read anyway: /'
	else
		tmpdir "$tmp/np" "TMPDIR .*/np can't be read: permission denied; set TMPDIR to a folder you can read and write\$" | sed 's/^/unreadable: /'
	fi
	;;
linked-config)
	ln proctor/proctor.yaml proctor/other.yaml || exit 9
	if [ -e proctor/PROCTOR.YAML ]; then
		names='letter case ignored'
		want='^proctor validate: MODE-01: -c proctor/PROCTOR.YAML names a file that .*/proctor lists under 2 names (other.yaml, proctor.yaml: hard links to one file), so Proctor can.t tell which proctor.yaml it is; give -c as the folder lists it$'
	else
		names='letter case kept'
		want='^proctor validate: MODE-01: -c proctor/PROCTOR.YAML names no file; '
	fi
	proctor validate -c proctor/PROCTOR.YAML >"$tmp/stderr" 2>&1
	echo "$names: exit $?: $(counted "$want")"
	;;
*)
	echo "unknown case $1" >&2
	exit 9
	;;
esac
