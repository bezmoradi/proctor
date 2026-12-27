#!/bin/sh
set -eu
. proctor/environments/selfcheck/trust-approval/env/repositories.sh
cli_repositories readme suppress suppressbig suppressnul suppresslarge
mv=$dir/movesrc
mkdir -p "$mv/proctor/fixtures" "$mv/docs" "$mv/app"
git -C "$mv" init -q -b main
printf 'project: trust-suppressions-move\nmanifest: manifest.yaml\n' >"$mv/proctor/proctor.yaml"
printf 'specifications: []\n' >"$mv/proctor/manifest.yaml"
code='package app\n\nfunc %s(c interface{ Close() error }) {\n\tc.Close() //nolint:errcheck\n}\n'
printf "$code" snippet >"$mv/docs/snippet.txt"
printf "$code" fixture >"$mv/proctor/fixtures/close.go"
printf "$code" keep >"$mv/app/keep.go"
git -C "$mv" add -A
git -C "$mv" commit -qm base
for c in movedoc copyprotected renameapp copyapp; do
	git -C "$mv" checkout -q -b "feature-$c" main
	case $c in
	movedoc) git -C "$mv" mv docs/snippet.txt app/run.go ;;
	copyprotected) cp "$mv/proctor/fixtures/close.go" "$mv/app/close.go" && git -C "$mv" add app/close.go ;;
	renameapp) git -C "$mv" mv app/keep.go app/kept.go ;;
	copyapp) cp "$mv/app/keep.go" "$mv/app/copy.go" && git -C "$mv" add app/copy.go ;;
	esac
	git -C "$mv" commit -qm "$c"
	merged_clone "$mv" "$c" "$dir/move-$c"
done
cat >"$dir/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
BINDING
