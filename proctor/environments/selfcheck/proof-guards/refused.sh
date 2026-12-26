#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo refused
mkdir -p .github proctor/proofs calc
printf '* @owner\n' >.github/CODEOWNERS
printf 'project: proofs\nmanifest: manifest.yaml\nenvironment: { up: env/up.sh, down: env/down.sh }\ndrivers:\n  cli: { official: cli, policy: { commands: { ok: { program: echo, args: [hello], kind: observe } } } }\n' >proctor/proctor.yaml
printf 'scenarios:\n  - id: A-1\n    name: a command that greets\n    steps:\n      - { id: ok, do: cli.run, with: { command: ok }, expect: { equal: { $.exit_code: 0, $.stdout_text: "hello\\n" } } }\n' >proctor/specs/a.yaml
cp proctor/manifest.yaml "$tmp/without"
printf 'proofs:\n  - { id: same, path: proofs/same.yaml }\n' >>proctor/manifest.yaml
printf 'proofs:\n  - { id: SAME-1, name: the same number comes back, function: calc.Same, ensures: ["result == a"] }\n' >proctor/proofs/same.yaml
printf 'module example.invalid/calc\n\ngo 1.24\n' >go.mod
printf 'package calc\n\nfunc Same(a int) int { return a }\n' >calc/calc.go
printf '#!/bin/sh\nexec "$@"\n' >"$tmp/wrap.sh"
printf 'program\n' >"$tmp/app"
chmod +x "$tmp/wrap.sh"
app_sum=$(sha256sum "$tmp/app" 2>/dev/null || shasum -a 256 "$tmp/app") || exit 9
cat >proctor/env/up.sh <<S
#!/bin/sh
printf 'environment: review\nprograms: { app: { path: "$tmp/app", built_sha256: ${app_sum%% *} } }\ndrivers: { cli: { wrapper: ["$tmp/wrap.sh"] } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
commit proofs

shown() {
	echo "== $1"
	shift
	"$@" >"$tmp/said" 2>&1
	code=$?
	grep -E 'PRF-|proof file|^RESULT|^PASS' "$tmp/said" | sed "s#$tmp#TMP#g"
	echo "exit $code"
}
rehearse() {
	proctor run --authoritative --rehearse --base HEAD --no-progress --report "$tmp/report.json"
}
shown rehearsal rehearse
shown authoritative proctor run --authoritative --base HEAD --no-progress --report "$tmp/report.json"
echo "in the report: $(grep -c '"PRF-05: ' "$tmp/report.json")"
shown local proctor run --no-progress
shown local-brief proctor run --brief
printf 'proofs:\n  - { id: SAME-1, name: n, function: calc.Same, ensures: [] }\n' >proctor/proofs/same.yaml
commit unreadable
shown rehearsal-of-a-proof-without-rules rehearse
cp "$tmp/without" proctor/manifest.yaml
rm -r proctor/proofs
commit without
shown rehearsal-without-proofs rehearse
shown local-without-proofs proctor run --no-progress
