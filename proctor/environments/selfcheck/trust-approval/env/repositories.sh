#!/bin/sh
dir=$PROCTOR_INSTANCE_DIR
export GIT_AUTHOR_NAME=selfcheck GIT_AUTHOR_EMAIL=selfcheck@example.invalid GIT_COMMITTER_NAME=selfcheck GIT_COMMITTER_EMAIL=selfcheck@example.invalid
export GIT_AUTHOR_DATE=2026-01-01T00:00:00Z GIT_COMMITTER_DATE=2026-01-01T00:00:00Z GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
merged_clone() {
	git -C "$1" checkout -q main
	git clone -q "$1" "$3"
	git -C "$3" merge -q --no-ff -m merge "origin/feature-$2"
}
cli_repositories() {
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
	for c in "$@"; do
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
		merged_clone "$cli" "$c" "$dir/cli-$c"
	done
}
