#!/bin/sh
set -u
export GIT_AUTHOR_NAME=selfcheck GIT_AUTHOR_EMAIL=selfcheck@example.invalid GIT_COMMITTER_NAME=selfcheck GIT_COMMITTER_EMAIL=selfcheck@example.invalid
export GIT_AUTHOR_DATE=2026-01-01T00:00:00Z GIT_COMMITTER_DATE=2026-01-01T00:00:00Z GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
tmp=$(mktemp -d) || exit 9
trap 'rm -rf "$tmp"' EXIT
r=$tmp/repo
mkdir "$r" || exit 9
cd "$r" || exit 9
git init -q -b main || exit 9
proctor init --project "refusals-$1" >/dev/null || exit 9

commit() {
	git add -A && git commit -qm "$1" || exit 9
}

testmerge() {
	commit base
	git checkout -q -b feature || exit 9
	echo >>proctor/specs/health.yaml
	commit feature
	git checkout -q main || exit 9
	git merge -q --no-ff -m merge feature || exit 9
	printf '{"pull_request":{"number":1,"head":{"sha":"%s"}}}' "$(git rev-parse feature)" >"$tmp/event.json"
	export GITHUB_EVENT_NAME=pull_request GITHUB_EVENT_PATH=$tmp/event.json GITHUB_SHA
	GITHUB_SHA=$(git rev-parse HEAD)
}

run() {
	"$@" 2>&1
	echo "exit $?"
}

case=$1
case $1 in
diff-missing-commit)
	commit one
	run proctor diff --base nope --head HEAD
	;;
diff-no-commit)
	run proctor diff --base HEAD --working-tree
	;;
diff-config-root)
	commit one
	run proctor diff --base HEAD --head HEAD -c proctor.yaml
	;;
diff-outside-git)
	commit one
	mkdir "$tmp/plain" || exit 9
	run proctor diff --base HEAD --head HEAD -r "$tmp/plain"
	;;
diff-folders-repo)
	commit one
	run proctor diff --base-dir . --head-dir . -r "$tmp/nowhere"
	;;
diff-event-array)
	commit one
	echo '[1]' >"$tmp/event.json"
	GITHUB_EVENT_NAME=push GITHUB_EVENT_PATH=$tmp/event.json GITHUB_SHA=$(git rev-parse HEAD) run proctor diff --github-event
	;;
diff-event-head)
	commit one
	git commit -q --allow-empty -m two || exit 9
	printf '{"before":"%s","after":"%s"}' "$(git rev-parse HEAD~1)" "$(git rev-parse HEAD)" >"$tmp/event.json"
	GITHUB_EVENT_NAME=push GITHUB_EVENT_PATH=$tmp/event.json GITHUB_SHA=$(git rev-parse HEAD) run proctor diff --github-event --head HEAD~1
	;;
diff-mutants-broken)
	printf 'mutation: { mutants: mutants.yaml }\n' >>proctor/proctor.yaml
	printf -- '- id: M-01\n  title: t\n  killed_by: [HLT-001]\n  edits: [{ file: app.txt, find: a, replace: b }]\n' >proctor/mutants.yaml
	echo a >app.txt
	commit base
	printf -- '- id: M-01\n  title: t\n  nope: 1\n' >proctor/mutants.yaml
	commit head
	run proctor diff --base HEAD~1 --head HEAD
	;;
approval-no-token)
	testmerge
	run proctor ci approval
	;;
approval-bad-repository)
	testmerge
	GITHUB_TOKEN=dummy GITHUB_REPOSITORY=notarepo run proctor ci approval
	;;
approval-unreachable)
	testmerge
	GITHUB_TOKEN=dummy GITHUB_REPOSITORY=owner/name GITHUB_API_URL=http://127.0.0.1:1 run proctor ci approval
	;;
validate-config-folder)
	commit one
	run proctor validate -c proctor
	;;
validate-missing-repo)
	run proctor validate -r "$tmp/nowhere"
	;;
validate-commit-typo)
	commit one
	run proctor validate --commit nope
	;;
pin-official)
	commit one
	run proctor drivers pin http
	;;
pin-bad-manifest)
	sed 's/^  http: { official: http }$/&\
  repo: { command: [python3, driver.py], image: "python:3.13-slim", operations: { read: observe } }/' proctor/proctor.yaml >"$tmp/proctor.yaml" || exit 9
	mv "$tmp/proctor.yaml" proctor/proctor.yaml || exit 9
	mkdir "$tmp/bin" || exit 9
	printf '#!/bin/sh\necho "not a manifest"\n' >"$tmp/bin/docker" || exit 9
	chmod +x "$tmp/bin/docker" || exit 9
	commit one
	PATH=$tmp/bin:$PATH run proctor drivers pin repo
	;;
run-no-binding)
	printf '#!/bin/sh\nexit 0\n' >proctor/env/up.sh
	commit one
	run proctor run --no-progress
	;;
html-stale)
	echo a >app.txt
	commit one
	sum=$(git hash-object app.txt)
	cat >"$tmp/report.json" <<REPORT
{"result":"passed","exit_code":0,"mode":"local","command":"mutate","provenance":{"proctor_version":"0.24.0","repository":"$r","config":"proctor/proctor.yaml","mutants":"proctor/mutants.yaml"},"baseline":{"id":"baseline","verdict":"passed","failed_scenarios":[],"duration_ms":1},"mutants":[{"id":"M-01","verdict":"killed","edits":[{"file":"app.txt","find":"zzz","replace":"b"}],"files":[{"file":"app.txt","sha256_before":"$sum","sha256_after":"$sum"}],"failed_scenarios":["HLT-001"],"duration_ms":1}],"counts":{"killed":1}}
REPORT
	run proctor mutants html "$tmp/report.json" --out "$tmp/pages"
	;;
validate-drivers)
	mkdir -p proctor/drivers/pinless proctor/drivers/imageless || exit 9
	touch proctor/drivers/pinless/main.py proctor/drivers/imageless/main.py || exit 9
	awk '{ print } /^  http: \{ official: http \}$/ { print "  pinless: { command: [python3, main.py], image: \"python:3.13-slim\", operations: { get: observe } }"; print "  imageless: { command: [python3, main.py], operations: { get: observe } }"; print "  typo: { official: httpp }" }' proctor/proctor.yaml >"$tmp/proctor.yaml" || exit 9
	mv "$tmp/proctor.yaml" proctor/proctor.yaml || exit 9
	commit one
	run proctor validate --drivers-in-images
	;;
rerun-stale)
	commit one
	echo '{"scenarios":[{"id":"GONE-001","result":"FAIL"}]}' >"$tmp/report.json"
	run proctor run --no-progress --rerun-failed "$tmp/report.json"
	;;
nearest-config)
	mkdir -p sub/deeper || exit 9
	cp -R proctor sub/ || exit 9
	commit one
	(cd sub/deeper && proctor validate | grep '^Configuration:' && proctor validate -c proctor/proctor.yaml | grep '^Configuration:') || exit 9
	proctor validate -r sub/deeper | grep '^Configuration:' || exit 9
	proctor validate | grep '^Configuration:' || exit 9
	(cd sub && proctor diff --base HEAD | grep '^Configuration:') || exit 9
	;;
report-protected)
	mkdir .github || exit 9
	commit one
	run proctor run --no-progress --report proctor/r.json
	run proctor mutate --no-progress --report .github/r.json
	(cd proctor/specs && run proctor discover --no-progress --report ../r.json)
	for f in proctor/r.json .github/r.json; do
		[ -e "$f" ] && echo "$f written"
	done
	echo "looked"
	;;
report-identity)
	mkdir .github || exit 9
	commit one
	upper=proctor
	top=$r
	if [ proctor/proctor.yaml -ef PROCTOR/proctor.yaml ] && [ "$r" -ef "$tmp/REPO" ]; then
		upper=PROCTOR
		top=$tmp/REPO
	fi
	try() {
		proctor "$@" --no-progress >"$tmp/out" 2>&1
		code=$?
		if grep -q 'is inside the protected paths of proctor/proctor.yaml' "$tmp/out"; then
			echo "protected, exit $code"
		else
			echo "exit $code"
		fi
	}
	try run --ready-timeout 1s --report "$upper/r1.json"
	try run --ready-timeout 1s --report "$top/proctor/r2.json"
	try run --ready-timeout 1s --report Codeowners
	try run --report proctor/r3.json --ready-timeout 0
	try mutate --report proctor/r4.json --mutants ,
	try run --report proctor/r5.json --only ""
	try run --report proctor/r6.json -c ./proctor/proctor.yaml
	try run --json --report proctor/r7.json ""
	echo "written: $(find . -path ./.git -prune -o -type f \( -iname 'r[0-9].json' -o -iname codeowners \) -print | sort | tr '\n' ' ')"
	;;
nearest-base)
	mkdir sub || exit 9
	cp -R proctor sub/ || exit 9
	echo app >sub/app.txt
	commit base
	git rm -rq sub/proctor || exit 9
	commit head
	cd sub || exit 9
	run proctor diff --base HEAD~1
	run proctor diff --base HEAD~1 -c proctor/proctor.yaml | grep -E '^(Configuration|exit)'
	;;
report-array)
	echo '[1]' >"$tmp/report.json"
	run proctor report show HLT-001 "$tmp/report.json"
	;;
json-pin)
	commit one
	proctor drivers pin --json nosuch
	;;
json-mutate)
	commit one
	proctor mutate --json --no-progress
	;;
json-nearest)
	mkdir sub || exit 9
	touch sub/proctor || exit 9
	commit one
	proctor run --json --no-progress -r sub
	;;
json-run)
	sed 's|127.0.0.1:8080|127.0.0.1:9|' proctor/env/up.sh >"$tmp/up.sh" && cat "$tmp/up.sh" >proctor/env/up.sh || exit 9
	commit one
	proctor run --json --no-progress --ready-timeout 1s
	;;
json-report-gone)
	mkdir "$tmp/rd" || exit 9
	sed 's|^set -eu$|set -eu; rm -rf "$RD"|; s|127.0.0.1:8080|127.0.0.1:9|' proctor/env/up.sh >"$tmp/up.sh" && cat "$tmp/up.sh" >proctor/env/up.sh || exit 9
	commit one
	proctor run --authoritative --rehearse --base HEAD --json --ready-timeout 1s --report "$tmp/rd/r.json" --environment-var RD="$tmp/rd"
	;;
text-report-gone)
	mkdir "$tmp/rd" || exit 9
	sed 's|^set -eu$|set -eu; rm -rf "$RD"|; s|127.0.0.1:8080|127.0.0.1:9|' proctor/env/up.sh >"$tmp/up.sh" && cat "$tmp/up.sh" >proctor/env/up.sh || exit 9
	commit one
	proctor run --authoritative --rehearse --base HEAD --ready-timeout 1s --report "$tmp/rd/r.json" --environment-var RD="$tmp/rd"
	;;
json-local-report-gone)
	mkdir "$tmp/rd" || exit 9
	sed 's|^set -eu$|set -eu; rm -rf "$RD"|; s|127.0.0.1:8080|127.0.0.1:9|' proctor/env/up.sh >"$tmp/up.sh" && cat "$tmp/up.sh" >proctor/env/up.sh || exit 9
	commit one
	RD=$tmp/rd proctor run --json --no-progress --ready-timeout 1s --report "$tmp/rd/r.json"
	;;
rehearse-series-moved)
	cp proctor/proctor.yaml "$tmp/head.yaml" || exit 9
	sed '/^requires:$/d; /^  proctor: ".*"$/d' "$tmp/head.yaml" >"$tmp/base.yaml" || exit 9
	{ printf 'requires:\n  proctor: "0.1"\n'; cat "$tmp/base.yaml"; } >proctor/proctor.yaml || exit 9
	commit base
	cat "$tmp/head.yaml" >proctor/proctor.yaml || exit 9
	commit head
	run proctor run --authoritative --rehearse --base HEAD~1 --report "$tmp/r.json"
	run proctor run --authoritative --rehearse --base HEAD~1 --report "$tmp/r.json" --brief
	run proctor report verdict "$tmp/r.json"
	;;
text-local-report-gone | text-local-report-gone-selected)
	mkdir "$tmp/rd" || exit 9
	rm -rf proctor/specs/* || exit 9
	cat >proctor/proctor.yaml <<'YAML'
project: refusals-text-local-report-gone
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
	printf 'scenarios:\n  - id: GRT-001\n    name: says hello\n    steps:\n      - id: hello\n        do: cli.run\n        with: { command: hello }\n        expect: { equal: { $.exit_code: 0, $.stdout_text: "hello\\n" } }\n' >proctor/specs/hello.yaml
	printf '#!/bin/sh\nset -eu\nrm -rf "$RD"\nprintf "environment: %%s\\n" "$PROCTOR_INSTANCE_NAME" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' >proctor/env/up.sh
	commit one
	set --
	[ "$case" = text-local-report-gone-selected ] && set -- --only GRT-001
	RD=$tmp/rd proctor run --no-progress --report "$tmp/rd/r.json" "$@"
	;;
*)
	echo "run.sh: no case $1" >&2
	exit 9
	;;
esac
