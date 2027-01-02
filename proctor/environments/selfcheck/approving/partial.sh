#!/bin/sh
. proctor/environments/selfcheck/approving/lib.sh
app ordered took
sed -i.bak 's/^drivers:$/drivers:\
  http: { official: http }/' proctor/proctor.yaml
sed -i.bak 's/^drivers: { cli/drivers: { http: { base_url: "http:\/\/127.0.0.1:9", user_agent: check }, cli/; s/drivers: { cli/drivers: { http: { base_url: "http:\/\/127.0.0.1:9", user_agent: check }, cli/' proctor/env/up.sh
rm proctor/proctor.yaml.bak proctor/env/up.sh.bak
printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n  - { id: b, path: specs/b.yaml }\n' >proctor/manifest.yaml
cat >proctor/specs/b.yaml <<'Y'
scenarios:
  - id: OTHER
    name: sends a file
    steps:
      - { id: send, do: http.request, identity: nobody, with: { method: POST, path: /things, headers: { Content-Type: application/octet-stream }, body_file: fixtures/body.bin }, expect: { equal: { $.status: 201, $.body.kept: "one" } }, waive: { EXE-07: never run here } }
Y
printf 'identities: { nobody: { type: none } }\n' >>proctor/proctor.yaml
mkdir proctor/fixtures
echo one >proctor/fixtures/body.bin
commit base
chosen() {
	echo "== $1"
	shift
	rm -rf "$tmp/received"
	proctor run --no-progress --instances 1 --received "$tmp/received" --report "$tmp/report.json" "$@" >"$tmp/said" 2>&1
	echo "run exit $?"
	sed -nE 's/^(INVALID|RESULT:) +/\1 /p' "$tmp/said"
}
answered() { approves n "$1" | grep -E '^(Approve|proctor approve:|approve exit)'; }
chosen "only the scenario with a transcript" --only ONE
cp "$tmp/report.json" "$tmp/failed.json"
answered ONE
chosen "the failed one of that report" --rerun-failed "$tmp/failed.json"
answered ONE
echo two >proctor/fixtures/body.bin
echo "== the file of the other scenario changed after the run"
answered ONE
rm proctor/fixtures/body.bin
chosen "the file of the other scenario is gone" --only ONE
