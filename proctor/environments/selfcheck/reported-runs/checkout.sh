#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

repo checkout
authoritative_binding
mkdir -p proctor/drivers/app
cat >"$tmp/reads.sed" <<S
s#said = params.*#said = open("$tmp/checkout/app.txt").read().strip()\\
    if params["args"]["what"] == "leave":\\
        open("$tmp/checkout/left.txt", "w").close()#
S
sed -f "$tmp/reads.sed" "$here/proctor/environments/selfcheck/review/reader.py" >proctor/drivers/app/driver.py
cat >proctor/proctor.yaml <<'Y'
project: reported-checkout
manifest: manifest.yaml
drivers:
  app: { command: [python3, driver.py], operations: { read: observe }, policy: {} }
environment: { up: env/up.sh, down: env/down.sh, instances: { max: 2 } }
Y
cat >proctor/env/up.sh <<S
#!/bin/sh
printf 'environment: review\nprograms: { app: { path: "$tmp/app", built_sha256: $sum } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
spec() {
	cat >proctor/specs/a.yaml <<Y
scenarios:
  - { id: A-1, name: the application answers right, steps: [{ id: s, do: app.read, with: { what: $1 }, expect: { equal: { \$.said: right } } }] }
Y
}
rehearse() {
	label=$1
	shift
	lines=9 say "$label" "  the checkout isn't the tested commit  started|^NOT THE COMMIT +driver app|tested commit: [A-Za-z.]+ (isn't (as|in) the commit|is)|^RESULT: [A-Z]+" proctor run --authoritative --rehearse --base "${base:-HEAD}" --report "$tmp/r.json" "$@"
	echo "$label report: $(python3 -c 'import json, sys; print([" ".join(d.get("checkout_differs", "same").split()[:2]) for d in json.load(open(sys.argv[1]))["drivers"]])' "$tmp/r.json")"
}

spec look
echo wrong >app.txt
commit wrong
rehearse clean-wrong
echo right >app.txt
rehearse uncommitted
rehearse two-instances --instances 2
commit right
rehearse clean-right
echo note >notes.txt
rehearse unrelated
rm notes.txt
echo wrong >app.txt
commit wrong-again
base=HEAD~1 rehearse other-commit --commit HEAD~1
echo right >app.txt
spec leave
commit leaves
rehearse left-during
rm left.txt
say local "checkout isn't|^RESULT: [A-Z]+" proctor run --no-progress
