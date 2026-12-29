#!/bin/sh
tmp=$(mktemp -d) || exit 9
checks=$PWD/proctor/environments/selfcheck
. proctor/environments/selfcheck/reported-runs/hidden.sh
project hidden
echo "scenarios: [{ id: A-1, name: n, $(step logs 00 'equal: { $.exit_code: 0 }, contains: { $.stdout_text: logged }') }]" >proctor/specs/a.yaml
commit base
python3 -I "$checks/reported-runs/hidden.py" "$tmp" "${part:-scripts}"
