#!/bin/sh
set -eu
if exe=$(readlink "/proc/$PPID/exe" 2>/dev/null); then
	bin=$(dirname "$exe")
else
	bin=$(dirname "$(command -v proctor-sim)")
fi
if [ ! -x "$bin/proctor-sim" ]; then
	echo "up: proctor-sim isn't in $bin" >&2
	exit 1
fi
dir=$PROCTOR_INSTANCE_DIR
export GIT_AUTHOR_NAME=selfcheck GIT_AUTHOR_EMAIL=selfcheck@example.invalid GIT_COMMITTER_NAME=selfcheck GIT_COMMITTER_EMAIL=selfcheck@example.invalid
export GIT_AUTHOR_DATE=2026-01-01T00:00:00Z GIT_COMMITTER_DATE=2026-01-01T00:00:00Z GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
src=$dir/src
mkdir -p "$src/proctor/specs" "$src/proctor/team" "$src/.github" "$dir/events"
git -C "$src" init -q -b main
printf 'project: trust-approval\nmanifest: manifest.yaml\n' >"$src/proctor/proctor.yaml"
printf 'specifications: []\n' >"$src/proctor/manifest.yaml"
printf 'a: 1\n' >"$src/proctor/specs/a.yaml"
printf 'b: 1\n' >"$src/proctor/team/b.yaml"
printf '/proctor/ @owner\n/proctor/team/ @org/team\n/.github/ @owner\n' >"$src/.github/CODEOWNERS"
git -C "$src" add -A
git -C "$src" commit -qm base
for c in label team; do
	git -C "$src" checkout -q -b "feature-$c" main
	case $c in
	label) printf 'a: 2\n' >"$src/proctor/specs/a.yaml" ;;
	team) printf 'b: 2\n' >"$src/proctor/team/b.yaml" ;;
	esac
	git -C "$src" commit -qam "$c"
	git -C "$src" checkout -q main
	git clone -q "$src" "$dir/$c"
	git -C "$dir/$c" checkout -q main
	git -C "$dir/$c" merge -q --no-ff -m merge "origin/feature-$c"
done
cli=$dir/clisrc
mkdir -p "$cli/proctor" "$cli/.github" "$cli/input/owned" "$cli/input/free" "$cli/input/mail"
git -C "$cli" init -q -b main
cat >"$cli/proctor/proctor.yaml" <<'CONFIG'
project: trust-approval-cli
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        owned: { program: cat, args: [input/owned/data.json], kind: observe }
        free: { program: cat, args: [input/free/data.json], kind: observe }
        mail: { program: cat, args: [input/mail/data.json], kind: observe }
CONFIG
printf 'specifications: []\n' >"$cli/proctor/manifest.yaml"
printf '1\n' >"$cli/proctor/notes.txt"
for f in owned free mail; do printf '1\n' >"$cli/input/$f/data.json"; done
printf '1\n' >"$cli/README.md"
printf '/proctor/ @owner\n/.github/ @owner\n/input/owned/ @alice\n/input/mail/ dev@example.com\n' >"$cli/.github/CODEOWNERS"
git -C "$cli" add -A
git -C "$cli" commit -qm base
for c in owned free mail mixed readme badkey badprogram suppress suppressbig suppressnul suppresslarge; do
	git -C "$cli" checkout -q -b "feature-$c" main
	case $c in
	owned | free | mail) printf '2\n' >"$cli/input/$c/data.json" ;;
	mixed) printf '2\n' >"$cli/input/free/data.json" && printf '2\n' >"$cli/proctor/notes.txt" ;;
	readme) printf '2\n' >"$cli/README.md" ;;
	badkey) printf 'colour: red\n' >>"$cli/proctor/proctor.yaml" ;;
	suppress) mkdir -p "$cli/app" && printf 'package app\n\nfunc run(c interface{ Close() error }) {\n\tc.Close() //nolint:errcheck\n}\n' >"$cli/app/server.go" && git -C "$cli" add app/server.go ;;
	suppressbig) mkdir -p "$cli/app" && awk 'BEGIN { print "package app"; for (i = 0; i < 20000; i++) print "var _ = 0000000000000000000000000000000000000000000000000000"; print "func run(c interface{ Close() error }) { c.Close() } //nolint:errcheck" }' >"$cli/app/big.go" && git -C "$cli" add app/big.go ;;
	suppresslarge) mkdir -p "$cli/app" && awk 'BEGIN { print "{"; for (i = 0; i < 100000; i++) printf "  \"node_modules/package-%d\": { \"version\": \"1.0.%d\", \"integrity\": \"sha512-0000000000000000\" },\n", i, i; print "  \"x\": \"c.Close() //nolint:errcheck\"\n}" }' >"$cli/app/lock.json" && git -C "$cli" add app/lock.json ;;
	suppressnul) mkdir -p "$cli/app" && printf 'package app\n\000\nfunc run(c interface{ Close() error }) {\n\tc.Close() //nolint:errcheck\n}\n' >"$cli/app/blob.go" && git -C "$cli" add app/blob.go ;;
	badprogram) sed 's/free: { program: cat,/free: { program: 5,/' "$cli/proctor/proctor.yaml" >"$cli/proctor/proctor.yaml.new" && mv "$cli/proctor/proctor.yaml.new" "$cli/proctor/proctor.yaml" ;;
	esac
	git -C "$cli" commit -qam "$c"
	git -C "$cli" checkout -q main
	git clone -q "$cli" "$dir/cli-$c"
	git -C "$dir/cli-$c" checkout -q main
	git -C "$dir/cli-$c" merge -q --no-ff -m merge "origin/feature-$c"
done
mv=$dir/movesrc
mkdir -p "$mv/proctor/fixtures" "$mv/docs" "$mv/app"
git -C "$mv" init -q -b main
printf 'project: trust-approval-move\nmanifest: manifest.yaml\n' >"$mv/proctor/proctor.yaml"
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
	git -C "$mv" checkout -q main
	git clone -q "$mv" "$dir/move-$c"
	git -C "$dir/move-$c" checkout -q main
	git -C "$dir/move-$c" merge -q --no-ff -m merge "origin/feature-$c"
done
event() {
	printf '{"pull_request":{"number":1,"created_at":"%s","head":{"sha":"%s","ref":"feature-%s","repo":{"full_name":"o/%s"}},"base":{"ref":"main"}}}\n' "$3" "$4" "$2" "$1" >"$dir/events/$1.json"
}
event oldrun label 2026-01-03T00:00:00Z d47dd35103fb58cfab6afef6eb7ee51cc21d3f45
event forced label 2026-01-01T01:00:00Z d47dd35103fb58cfab6afef6eb7ee51cc21d3f45
event fresh label 2026-01-01T01:00:00Z d47dd35103fb58cfab6afef6eb7ee51cc21d3f45
event samesec label 2026-01-01T01:00:00Z d47dd35103fb58cfab6afef6eb7ee51cc21d3f45
event teamnone team 2026-01-01T01:00:00Z f4c9982c801a39262b7a5e577c7cfe914445ac62
event teamrules team 2026-01-01T01:00:00Z f4c9982c801a39262b7a5e577c7cfe914445ac62
event cliowned owned 2026-01-01T01:00:00Z 6d62f0c375bfaa7bad9d75aa8e219cc72c70327c
event clifree free 2026-01-01T01:00:00Z 0477c2a47bc301cc2daa2d0c65eecc2cfef1683b
event clifreeowner free 2026-01-01T01:00:00Z 0477c2a47bc301cc2daa2d0c65eecc2cfef1683b
event clifreelabel free 2026-01-01T01:00:00Z 0477c2a47bc301cc2daa2d0c65eecc2cfef1683b
event climail mail 2026-01-01T01:00:00Z dd765d7ee3e7d8616de792768f9d43cd07db7629
event climixed mixed 2026-01-01T01:00:00Z 41945b489666aa182e14b8b4771f8b6bd82fe73b
event clireadme readme 2026-01-01T01:00:00Z 9a9a0d529743abfc8b6634e9a58709dc643e6ba2
event clibadkey badkey 2026-01-01T01:00:00Z 83f447c4e079938112ed6f194429490a4d36a6b0
event clibadprogram badprogram 2026-01-01T01:00:00Z 1b38c94e3cf992582c6ff5509e8a1064547954e2
event clisuppress suppress 2026-01-01T01:00:00Z 7e663b18c4783b2b07ddca5b88997f56a873ddd5
event clisuppressowner suppress 2026-01-01T01:00:00Z 7e663b18c4783b2b07ddca5b88997f56a873ddd5
: >"$dir/http.log"
"$bin/proctor-sim" http --file proctor/environments/selfcheck/trust-approval/environments/routes.yaml --addr 127.0.0.1:0 >"$dir/http.log" 2>&1 &
echo $! >"$dir/http.pid"
tries=0
while :; do
	port=$(sed -n 's/.*listening on https*:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$dir/http.log")
	[ -z "$port" ] || break
	tries=$((tries + 1))
	if [ "$tries" -gt 100 ]; then
		echo "up: no address in $dir/http.log" >&2
		cat "$dir/http.log" >&2
		exit 1
	fi
	sleep 0.1
done
cat >"$dir/binding.yaml" <<BINDING
environment: $PROCTOR_INSTANCE_NAME
drivers:
  cli: { values: { GITHUB_API_URL: "http://127.0.0.1:$port" } }
BINDING
