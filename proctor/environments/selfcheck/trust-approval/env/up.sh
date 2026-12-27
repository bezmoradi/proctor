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
. proctor/environments/selfcheck/trust-approval/env/repositories.sh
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
	merged_clone "$src" "$c" "$dir/$c"
done
cli_repositories owned free mail mixed readme badkey badprogram suppress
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
