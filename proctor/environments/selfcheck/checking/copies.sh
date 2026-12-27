#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
suite() {
	repo "$1"
	cat >proctor/proctor.yaml <<'Y'
project: copies
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli: { official: cli, policy: { commands: { see: { program: echo, args: [seen], kind: observe, targets: [see] } } } }
Y
	python3 - "$2" >proctor/specs/a.yaml <<'P'
import sys

print("scenarios:")
for start in range(0, int(sys.argv[1]), 100):
    print(f"  - id: s{start}\n    name: sees {start}\n    steps:")
    for i in range(start, start + 100):
        command = "missing" if i % 700 == 650 else "see"
        print(f"      - {{ id: s{i}, do: cli.run, with: {{ command: {command} }}, expect: {{ equal: {{ $.exit_code: 0, $.stdout_text: \"seen\\n\" }} }} }}")
P
	commit base
}
check() {
	python3 - "$1" "$2" "$tmp/said" <<'P'
import os, re, subprocess, sys

suite, cores, saved = sys.argv[1:]
run = subprocess.Popen(["proctor", "validate"], env=os.environ | {"GOMAXPROCS": cores}, stdout=open(saved, "w"), stderr=subprocess.STDOUT)
drivers = set()
while run.poll() is None:
    drivers.update(subprocess.run(["pgrep", "-P", str(run.pid), "-f", "proctor-driver-cli"], capture_output=True, text=True).stdout.split())
left = [d for d in drivers if subprocess.run(["ps", "-p", d], capture_output=True).returncode == 0]
refused = len(re.findall(r"steps\[\d+\]", open(saved).read()))
print(f"{suite} on {cores}: exit {run.returncode}, {len(drivers)} drivers, {len(left)} left, {refused} steps refused")
P
	sed -E 's/started in [0-9]+ms/started/' "$tmp/said" >"$tmp/$1-$2"
}
suite small 900
check small 8
suite large 2000
for cores in 1 2 8; do check large "$cores"; done
cmp "$tmp/large-1" "$tmp/large-2" && cmp "$tmp/large-1" "$tmp/large-8" && echo 'the same report each time'
