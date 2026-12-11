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
mkdir -p "$cli/proctor" "$cli/.github" "$cli/input/owned" "$cli/input/free"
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
CONFIG
printf 'specifications: []\n' >"$cli/proctor/manifest.yaml"
printf '1\n' >"$cli/input/owned/data.json"
printf '1\n' >"$cli/input/free/data.json"
printf '1\n' >"$cli/README.md"
printf '/proctor/ @owner\n/.github/ @owner\n/input/owned/ @owner\n' >"$cli/.github/CODEOWNERS"
git -C "$cli" add -A
git -C "$cli" commit -qm base
for c in owned free readme; do
	git -C "$cli" checkout -q -b "feature-$c" main
	case $c in
	owned) printf '2\n' >"$cli/input/owned/data.json" ;;
	free) printf '2\n' >"$cli/input/free/data.json" ;;
	readme) printf '2\n' >"$cli/README.md" ;;
	esac
	git -C "$cli" commit -qam "$c"
	git -C "$cli" checkout -q main
	git clone -q "$cli" "$dir/cli-$c"
	git -C "$dir/cli-$c" checkout -q main
	git -C "$dir/cli-$c" merge -q --no-ff -m merge "origin/feature-$c"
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
event cliowned owned 2026-01-01T01:00:00Z 42422335eb259852f024ea0a8f229468ac9caf2d
event clifree free 2026-01-01T01:00:00Z a068b9ba9c0446bbcf2cfaafbbc8fa913813eadb
event clifreelabel free 2026-01-01T01:00:00Z a068b9ba9c0446bbcf2cfaafbbc8fa913813eadb
event clireadme readme 2026-01-01T01:00:00Z 352e0739efc1461dec506946a8328aae59cc969c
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
