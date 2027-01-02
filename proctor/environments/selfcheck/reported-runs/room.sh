#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo room
config
passing
commit base
HOME=$tmp proctor run --no-progress --log always >"$tmp/out" 2>&1 || { cat "$tmp/out"; exit 9; }
python3 -I - "$tmp"/.proctor/logs/*.jsonl <<'P'
import json
import sys

WAITED_FOR = 2.2
with open(sys.argv[1]) as log:
    computer = next(line for line in map(json.loads, log) if line["msg"] == "computer")
available = computer["available_mb"] / 1024
if "error" in computer:
    print(computer["error"])
elif available >= WAITED_FOR:
    print(f"{WAITED_FOR} GB of memory is available, so a run can add an instance")
else:
    print(f"{available:.2f} GB of memory is available; this check waits for {WAITED_FOR} GB, a little more than the 2 GB with which a run adds an instance")
P
