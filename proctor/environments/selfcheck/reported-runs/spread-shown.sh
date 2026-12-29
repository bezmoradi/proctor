#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/spread.sh

runs 'after a panic' crash quiet
runs 'only its first lines' begin quiet
keeps='approved_log: true, '
runs 'in an approved log' crash quiet
keeps=''
SPREAD_KEY=another~one
scenario A-1 shows >proctor/specs/a.yaml
saves=', save: { value: { from: $.stdout_text, capture: "((?s).+)\n", secret: true } }'
scenario B-1 learns >proctor/specs/b.yaml
saves=''
checked 'learned by another instance' --instances 2
SPREAD_KEY=$plain
export SPREAD_FILES=yes
sed -i.bak 's/^drivers:/&\n  files: { official: fs, policy: { roots: [work] } }/' proctor/proctor.yaml && rm proctor/proctor.yaml.bak
keeps='transcript: true, '
more=', { id: read, do: files.read, with: { root: work, path: key, format: lines }, expect: { any: { $.lines: after } } }'
runs 'in the lines of a file' file quiet
