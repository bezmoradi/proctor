#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
. proctor/environments/selfcheck/reported-runs/hangs.sh
repo_whose_git_hangs later
echo 'mutation: { mutants: mutants.yaml }' >>proctor/proctor.yaml
cat >proctor/mutants.yaml <<'Y'
- id: M-1
  title: changes a file
  edits: [{ file: two, find: two, replace: three }]
Y
echo two >two
commit two
proctor mutate --no-progress --report ../out/mutants.json >"$tmp/mutate.out" 2>&1
[ $? -eq 1 ] || cat "$tmp/mutate.out"
mkdir "$tmp/plain" "$tmp/received" "$tmp/pages"
cp -R proctor "$tmp/plain"
printf '{"before":"%s","after":"%s"}\n' "$(git rev-parse HEAD~1)" "$(git rev-parse HEAD)" >"$tmp/event.json"
unset CI GITHUB_ACTIONS
hung ls-files SIGTERM proctor validate --json
SLOW=1 hung ls-files SIGINT proctor validate
hung ls-tree SIGINT proctor validate --commit HEAD
hung merge-base SIGTERM proctor diff --base HEAD~1
hung cat-file SIGINT proctor diff --base HEAD~1 --json
SLOW=1 hung ls-tree SIGTERM proctor diff --base HEAD~1 --brief
GITHUB_EVENT_NAME=push GITHUB_EVENT_PATH=$tmp/event.json GITHUB_SHA=$(git rev-parse HEAD) hung --verify SIGTERM proctor diff --github-event
hung "$tmp/received" SIGTERM proctor approve --all --received ../received
SECOND=1 hung "$tmp/plain" SIGINT proctor drivers pin -r ../plain
hung "$(cd "$tmp/pages" && pwd -P)" SIGTERM proctor mutants html ../out/mutants.json --out ../pages
hung_said
