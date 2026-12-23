#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
sum() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	else
		shasum -a 256 "$1" | cut -d' ' -f1
	fi
}

printf '#!/bin/sh\nexec "$@"\n' >"$tmp/wrap.sh"
chmod +x "$tmp/wrap.sh"
printf 'program\n' >"$tmp/app"
app_sum=$(sum "$tmp/app")
wrapper=$tmp/wrap.sh

lab() {
	repo "$1"
	mkdir -p .github deploy app/tools tools
	printf '* @owner\n' >.github/CODEOWNERS
	echo keep >deploy/a.txt
	printf 'echo base\n' >app/tools/run.sh
	ln -s ../app/tools/run.sh tools/link.sh
	ln -s app/tools tdir
	echo shown >proctor/shown.txt
	cat >proctor/proctor.yaml <<Y
project: review-trust
manifest: manifest.yaml
protected_paths: [deploy/]
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy:
      commands:
        gen: { program: sh, args: [${2:-app/tools/run.sh}], kind: act, targets: [out] }
        show: { program: cat, args: [proctor/shown.txt], kind: observe, targets: [out] }
Y
	cat >proctor/env/up.sh <<S
#!/bin/sh
printf 'environment: review\nprograms: { app: { path: "$tmp/app", built_sha256: $app_sum } }\ndrivers: { cli: { wrapper: ["$wrapper"] } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: the command runs
    steps:
      - { id: gen, do: cli.run, waive: { EXE-07: "its output is the claim" }, with: { command: gen }, expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: "base\n|head\n" } } }
      - { id: show, do: cli.run, with: { command: show }, expect: { equal: { $.exit_code: 0, $.stdout_text: "shown\n" } } }
Y
	commit base
}

rehearse() {
	label=$1
	want=$2
	shift 2
	rm -f "$tmp/r.json"
	say "$label" "$want" proctor run --authoritative --rehearse --base "${B:-HEAD~1}" --ready-timeout 1s --report "$tmp/r.json" "$@"
}

export lines=6
seen='INT-2[0-9]|RESULT: [A-Z]+|commands ran [a-z]+|"cli_commands": *"[a-z]+"'
for named in app/tools/run.sh tools/link.sh tdir/run.sh; do
	lab "named-$(echo "$named" | tr / -)" "$named"
	echo 'echo head' >app/tools/run.sh
	commit head
	rehearse "changed $named" "$seen"
	echo "$named $(tr -d ' \n' <"$tmp/r.json" | grep -oE '"cli_files_changed":\[[^]]*\]')"
done

lab protected
echo n >README
commit unprotected
rehearse unchanged "$seen"
sed 's/the command runs/the command ran/' proctor/specs/a.yaml >"$tmp/x" && cp "$tmp/x" proctor/specs/a.yaml
commit protected
rehearse protected-change 'INT-23|the tested commit makes [0-9]+ protected changes?|RESULT: [A-Z]+'
rehearse protected-approved 'INT-23|RESULT: [A-Z]+' --approved-head HEAD
rehearse protected-other-head "isn't the head this run tests|INT-23|RESULT: [A-Z]+" --approved-head HEAD~1
echo 'echo dirty' >app/tools/run.sh
rehearse checkout-dirty "INT-23|run in doesn.t hold the tested commit|HEAD is|app/tools/run|RESULT: [A-Z]+" --approved-head HEAD
git checkout -q app/tools/run.sh
B=HEAD~2 rehearse checkout-other "INT-23|run in doesn.t hold the tested commit|HEAD is|app/tools/run|RESULT: [A-Z]+" --commit HEAD~1

wrapper=$tmp/wrapper/w.sh
lab wrapper
cp "$tmp/wrap.sh" w.sh
chmod +x w.sh
commit wrapper
B=HEAD rehearse wrapper-inside "MODE-01|drivers.cli.wrapper|is inside the repository checkout"
mkdir gitbin
ln -s "$(command -v git)" gitbin/git
bin=$(dirname "$(command -v proctor)")
say git-inside 'MODE-09|git[^;:]*inside[^;:]*' env PATH="$tmp/wrapper/gitbin:$bin" proctor run --authoritative --rehearse --base HEAD --report "$tmp/r.json"
wrapper=$tmp/wrap.sh

lab tree
checks() {
	say "$1" "$2" proctor validate
	git add -A && git commit -qm "$1"
	say "$1-commit" "$2" proctor validate --commit HEAD
	git rm -rqf --cached . && git reset -q --hard HEAD~1 && git clean -fdq
}
ln -s ../app/tools/run.sh proctor/x.txt
checks link 'INT-13|proctor/x.txt[^;,]*'
rm -r deploy && ln -s app deploy
checks folder-link 'INT-13|should be a folder'
printf 'version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize 7\n' "$app_sum" >deploy/big
checks lfs 'INT-13|Git LFS pointer'
echo 'deploy/** filter=lfs' >.gitattributes
checks lfs-attribute 'INT-13|INT-14|filter[^;]*'
printf 'deploy/a.txt -diff\nproctor/shown.txt linguist-generated\nproctor/specs/a.yaml export-ignore\n' >.gitattributes
checks attributes 'INT-14|Git attribute "[a-z-]+"'
cp .github/CODEOWNERS CODEOWNERS
checks codeowners 'INT-11|more than one CODEOWNERS file[^;]*'
mkdir "$tmp/sub" && (cd "$tmp/sub" && git init -q && git commit -q --allow-empty -m s) && git -c protocol.file.allow=always submodule --quiet add "$tmp/sub" deploy/sub
checks submodule 'INT-13|deploy/sub[^;,]*'
if [ "$(id -u)" = 0 ]; then
	echo "unreadable: skipped for root"
else
	chmod 000 deploy/a.txt
	say unreadable 'INT-07|RESULT: [A-Z]+' proctor validate
	chmod 644 deploy/a.txt
fi

lab owners
git rm -q .github/CODEOWNERS
commit none
echo n >README
echo changed >deploy/a.txt
commit change
rehearse no-codeowners 'INT-25|has no CODEOWNERS' --approved-head HEAD
echo "hashed: $(tr -d ' \n' <"$tmp/r.json" | grep -oE '"protected_paths:[^"]*"')"

lab moved
echo two >deploy/b.txt
printf 'proctor/ @owner\n.github/ @owner\n/CODEOWNERS @owner\ndeploy/b.txt @owner\n' >.github/CODEOWNERS
commit owners
git mv deploy/a.txt deploy/c.txt
commit moved
rehearse unowned 'INT-25|gives an owner[^;]*|deploy/[abc].txt' --approved-head HEAD

port_of() {
	n=0
	while ! grep -q 'listening on' "$1"; do
		n=$((n + 1))
		[ "$n" -lt 100 ] || exit 9
		sleep 0.1
	done
	sed -n 's/.*listening on http:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$1"
}

github() {
	[ -z "${pid:-}" ] || kill "$pid"
	printf 'version: 1\nroutes:\n%s\n' "$1" >"$tmp/routes.yaml"
	: >"$tmp/sim.log"
	"$(dirname "$(command -v proctor)")/proctor-sim" http --file "$tmp/routes.yaml" --addr 127.0.0.1:0 >"$tmp/sim.log" 2>&1 &
	pid=$!
	port=$(port_of "$tmp/sim.log")
	export GITHUB_API_URL="http://127.0.0.1:$port" ACTIONS_ID_TOKEN_REQUEST_URL="http://127.0.0.1:$port/token" ACTIONS_ID_TOKEN_REQUEST_TOKEN=t
}
trap '[ -z "${pid:-}" ] || kill "$pid"; rm -rf "$tmp"' EXIT
export GITHUB_REPOSITORY=o/r GITHUB_TOKEN=x

lab github
echo n >README
commit head
real() {
	say "$1" "$2" proctor run --authoritative --base HEAD~1 --report "$tmp/r.json"
}
answers='INT-11|MODE-03|GitHub reports a CODEOWNERS error: [^;]*|GitHub.s answer has no errors list|OIDC token uses alg "[a-z]+"|OIDC token isn.t[^;,]*'
github '  - { id: errors, match: { method: GET, path: /repos/o/r/codeowners/errors }, respond: { json: { errors: [{ line: 3, kind: Invalid owner, path: .github/CODEOWNERS }] } } }
  - { id: token, match: { method: GET, path: /token }, respond: { json: { value: eyJhbGciOiJub25lIn0.eyJzdWIiOiJ4In0.eA } } }'
real codeowners-error "$answers"
github '  - { id: errors, match: { method: GET, path: /repos/o/r/codeowners/errors }, respond: { json: {} } }
  - { id: token, match: { method: GET, path: /token }, respond: { json: { value: not-a-token } } }'
real codeowners-no-list "$answers"

lab approvals
base=$(git rev-parse HEAD)
git checkout -qb feature
echo '#' >>proctor/env/down.sh
commit first
stale=$(git rev-parse HEAD)
echo '#' >>proctor/env/down.sh
commit second
pr_head=$(git rev-parse HEAD)
git checkout -q main
git merge -q --no-ff -m merge feature
merged=$(git rev-parse HEAD)
export GITHUB_EVENT_NAME=pull_request GITHUB_EVENT_PATH="$tmp/event.json" GITHUB_SHA="$merged"
printf '{"pull_request":{"number":1,"created_at":"2026-01-01T00:00:00Z","head":{"sha":"%s","ref":"feature","repo":{"full_name":"o/r"}},"base":{"ref":"main"}}}' "$pr_head" >"$tmp/event.json"
review() {
	printf '{ user: { login: owner }, state: %s, commit_id: "%s", submitted_at: "2026-01-0%sT00:00:00Z" }' "$1" "$2" "$3"
}
approval() {
	label=$1
	github "  - { id: reviews, match: { method: GET, path: /repos/o/r/pulls/1/reviews }, respond: { json: [$2] } }
  - { id: events, match: { method: GET, path: /repos/o/r/issues/1/events }, respond: { json: [] } }
  - { id: labels, match: { method: GET, path: /repos/o/r/issues/1/labels }, respond: { json: [] } }"
	say "$label" '"approved_head": ?(null|")|"how": ?"[a-z_]+"|approved an earlier head only' proctor ci approval
}
approval approved "$(review APPROVED "$pr_head" 2)"
approval approved-earlier "$(review APPROVED "$stale" 2)"
approval withdrawn "$(review APPROVED "$pr_head" 2), $(review CHANGES_REQUESTED "$pr_head" 3)"
approval dismissed "$(review DISMISSED "$pr_head" 2)"
approval approved-commented "$(review APPROVED "$pr_head" 2), $(review COMMENTED "$pr_head" 3)"
export GITHUB_EVENT_NAME=merge_group
printf '{"merge_group":{"base_sha":"%s","head_sha":"%s"}}' "$base" "$merged" >"$tmp/event.json"
say merge-group '"how": ?"[a-z_]+"' proctor ci approval
unset GITHUB_EVENT_NAME GITHUB_EVENT_PATH GITHUB_SHA GITHUB_API_URL GITHUB_REPOSITORY GITHUB_TOKEN ACTIONS_ID_TOKEN_REQUEST_URL ACTIONS_ID_TOKEN_REQUEST_TOKEN
