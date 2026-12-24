#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

c=proctor/environments/selfcheck/drivers-fake-scope/proctor.yaml
say brief 'step uploads .{0,50}' proctor run -c "$c" --brief --only FS-001,FS-003
say cause 'cause: .{0,58}' proctor run -c "$c" --no-progress --only FS-001,FS-003
say reaches-back 'cause: .{0,58}' proctor run -c "$c" --no-progress --only FS-001,FS-002
