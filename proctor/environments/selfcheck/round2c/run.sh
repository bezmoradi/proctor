#!/bin/sh
set -u
export GIT_AUTHOR_NAME=selfcheck GIT_AUTHOR_EMAIL=selfcheck@example.invalid GIT_COMMITTER_NAME=selfcheck GIT_COMMITTER_EMAIL=selfcheck@example.invalid
export GIT_AUTHOR_DATE=2026-01-01T00:00:00Z GIT_COMMITTER_DATE=2026-01-01T00:00:00Z GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
src=$(pwd)
tmp=$(mktemp -d) || exit 9
tmp=$(cd "$tmp" && pwd -P) || exit 9
trap 'rm -rf "$tmp"' EXIT
r=$tmp/repo
mkdir "$r" "$tmp/out" || exit 9
cd "$r" || exit 9
git init -q -b main || exit 9
proctor init --project "round2c-$1" >/dev/null || exit 9

commit() {
	git add -A && git commit -qm "$1" || exit 9
}

run() {
	"$@" >"$tmp/stdout" 2>"$tmp/stderr"
	code=$?
	sed "s|$tmp|@TMP@|g" "$tmp/stderr"
	echo "exit $code"
}

sha() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum | cut -d' ' -f1
	else
		shasum -a 256 | cut -d' ' -f1
	fi
}

written() {
	echo "written: $(find "$@" -type f -name '*.json' 2>/dev/null | sed "s|$tmp|@TMP@|g" | sort | tr '\n' ' ')"
}

case $1 in
report-link)
	commit one
	ln -s "$r/proctor/specs" "$tmp/out/link" || exit 9
	cd "$tmp/out" || exit 9
	run proctor run -r "$r" --no-progress --report link/../r1.json --only nosuch
	cd link || exit 9
	run proctor run -r "$r" --no-progress --report ../r2.json --only nosuch
	cd "$r" || exit 9
	written proctor
	mkdir "$tmp/away" || exit 9
	ln -s "$tmp/away" in || exit 9
	run proctor run --no-progress --browser-screenshots in/../shots --only nosuch
	ls -d "$tmp/shots" 2>/dev/null | sed "s|$tmp|@TMP@|"
	;;
report-protected-paths)
	printf 'protected_paths: ["golden/"]\n' >>proctor/proctor.yaml
	mkdir golden && touch golden/.keep || exit 9
	commit one
	run proctor run --report golden/r1.json --brief --json
	run proctor run --report golden/r2.json --authoritative
	run proctor run --report proctor/nosuch/r3.json
	run proctor run --report .GitHub/r4.json
	written golden proctor .github .GitHub
	;;
report-bad-config)
	commit one
	run proctor run --authoritative --base HEAD --report "$tmp/a.json" -c proctor.yaml
	run proctor run --report "$tmp/b.json" -r "$tmp/nowhere"
	run proctor mutate --report "$tmp/c.json" -c ./x/../p.yaml
	run proctor run --report "$tmp/d.json" -c proctor/nosuch.yaml
	run proctor run --report e.json -c ./x/../p.yaml
	written "$tmp" -maxdepth 1
	for f in a b c d; do
		printf '%s: ' "$f"
		grep -Eo '"(result|mode)": "[a-z_]+"|MODE-01|MODE-05|INT-08|doesn.t exist' "$tmp/$f.json" | sort -u | tr '\n' ' '
		echo
	done
	;;
config-under-file)
	commit one
	run proctor validate -c proctor/proctor.yaml/x.yaml
	;;
help-defaults)
	for c in run mutate discover; do
		printf '%s: %s\n' "$c" "$(proctor "$c" --help | grep -c 'default \[\]')"
	done
	;;
temp-shown)
	mkdir "$tmp/treal" || exit 9
	ln -s "$tmp/treal" "$tmp/tlink" || exit 9
	commit one
	export TMPDIR=$tmp/tlink
	proctor env up --json >"$tmp/up.json" 2>/dev/null
	grep -E '"(dir|logs|log)":' "$tmp/up.json" | sed "s|$tmp|@TMP@|g; s/^ *//"
	proctor env down >/dev/null 2>&1 || exit 9
	printf '#!/bin/sh\nexit 0\n' >proctor/env/up.sh
	commit two
	proctor run --no-progress 2>&1 | grep -o 'here [^ ]*' | sed "s|$tmp|@TMP@|g"
	;;
mutants-pages)
	echo a >app.txt
	commit one
	before=$(sha <app.txt)
	after=$(printf 'b\n' | sha)
	cat >"$tmp/report.json" <<REPORT
{"result":"passed","exit_code":0,"mode":"local","command":"mutate","provenance":{"proctor_version":"0.24.0","repository":"$r","config":"proctor/proctor.yaml","mutants":"proctor/mutants.yaml"},"baseline":{"id":"baseline","verdict":"passed","failed_scenarios":[],"duration_ms":1},"mutants":[{"id":"M-01","verdict":"killed","edits":[{"file":"app.txt","find":"a","replace":"b"}],"files":[{"file":"app.txt","sha256_before":"$before","sha256_after":"$after"}],"failed_scenarios":["HLT-001"],"duration_ms":1}],"counts":{"killed":1}}
REPORT
	proctor mutants html "$tmp/report.json" --out "$tmp/pages" | sed "s|$tmp|@TMP@|g"
	;;
differential-one-instance)
	rm -rf proctor || exit 9
	cp -R "$src/proctor/environments/selfcheck/discover-differential-clean" proctor || exit 9
	sed '/instances: { max: 2 }/d' proctor/proctor.yaml >"$tmp/p.yaml" && cat "$tmp/p.yaml" >proctor/proctor.yaml || exit 9
	commit one
	proctor validate 2>&1 | grep -o 'differential starts the reference on an instance of its own.*instances.max (1 when it isn.t set) is 1 in proctor/proctor.yaml'
	;;
parents)
	commit one
	proctor run --authoritative --pr-head HEAD --json --report "$tmp/r0.json" 2>/dev/null | grep -o 'INT-09: commit [0-9a-f]* has [^;]*;' | sed 's/[0-9a-f]\{40\}/SHA/'
	git commit -q --allow-empty -m two || exit 9
	proctor run --authoritative --pr-head HEAD --json --report "$tmp/r1.json" 2>/dev/null | grep -o 'INT-09: commit [0-9a-f]* has [^;]*;' | sed 's/[0-9a-f]\{40\}/SHA/'
	;;
repo-link)
	mkdir -p sub/deeper || exit 9
	cp -R proctor sub/ || exit 9
	commit one
	ln -s "$r/sub/deeper" "$tmp/out/link" || exit 9
	cd "$tmp/out" || exit 9
	run proctor validate -r link/..
	grep '^Configuration:' "$tmp/stdout"
	;;
wrapper-report-link)
	rm -rf proctor/specs/* || exit 9
	cat >proctor/proctor.yaml <<'YAML'
project: round2c-wrapper-report-link
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        hello: { program: sh, args: [-c, echo hello], kind: observe }
environment:
  up: env/up.sh
  down: env/down.sh
YAML
	printf 'specifications:\n  - { id: hello, path: specs/hello.yaml }\n' >proctor/manifest.yaml
	printf 'scenarios:\n  - id: HEL-001\n    name: says hello\n    steps:\n      - id: hello\n        do: cli.run\n        with: { command: hello }\n        expect: { equal: { $.exit_code: 0 } }\n' >proctor/specs/hello.yaml
	printf '#!/bin/sh\nset -eu\nprintf "environment: e\\ndrivers:\\n  cli:\\n    wrapper: [/bin/sh, --rw, %%s, --]\\n" "$MOUNT" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' >proctor/env/up.sh
	commit one
	mkdir -p "$tmp/mounted/sub" || exit 9
	ln -s "$tmp/mounted/sub" "$tmp/out/link" || exit 9
	proctor run --authoritative --rehearse --base HEAD --report "$tmp/out/link/../r.json" --environment-var MOUNT="$tmp/mounted" 2>&1 | grep -o 'MODE-06: --report [^ ]* and the binding.s drivers.cli.wrapper --rw [^ ]* overlap' | sed "s|$tmp|@TMP@|g"
	;;
*)
	echo "run.sh: no case $1" >&2
	exit 9
	;;
esac
