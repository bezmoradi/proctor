#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo steps-before
echo 'scenarios:' >proctor/specs/a.yaml

judged() {
	commit base
	proctor validate --json >"$tmp/report.json" 2>"$tmp/said"
	echo "validate exit $?"
	python3 - "$tmp/report.json" proctor/specs/a.yaml "$@" <<'P'
import json
import re
import sys

report, spec, *rules = sys.argv[1:]
findings = json.load(open(report))["report"].get("findings", [])
ids = re.findall(r"^  - id: (\S+)", open(spec).read(), re.M)
said = {i: [] for i in ids}
for f in findings:
    named = re.search(r"(?:scenario|table) (\S+)", f["message"])
    if named and named[1] in said and f["rule"] not in rules:
        continue
    if not named or named[1] not in said:
        print(f["rule"], f["message"])
        continue
    text = f["message"].split(" ", 2)[2]
    text = re.sub(r", which the scenario didn't create.*which weakens the check", "", text)
    text = re.sub(r", so data from an earlier run could match.*", "", text)
    said[named[1]].append(f["rule"] + ": " + text)
for i in ids:
    print(i + ": " + ("; ".join(said[i]) or "accepted"))
P
}
