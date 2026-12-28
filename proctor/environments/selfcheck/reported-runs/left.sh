#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
trap 'chmod -R u+w "$tmp"; rm -rf "$tmp"' EXIT
said='^proctor run: TMP|couldn.t be removed|remove it by hand|PROCTOR_ENV_FILE, which can hold secrets|^RESULT: [A-Z]+'
lines=4

repo base
config
passing
authoritative_binding
printf 'mkdir locked && : >locked/file && chmod 500 locked\n' >>proctor/env/up.sh
commit base
say "the base commit's environment" "$said" proctor run --no-progress --authoritative --rehearse --base HEAD --report "$tmp/report.json"

repo values
config
passing
commit base
say "nothing left" "$said" proctor run --no-progress
printf 'rm "$PROCTOR_ENV_FILE" && mkdir "$PROCTOR_ENV_FILE" && : >"$PROCTOR_ENV_FILE/file"\n' >>proctor/env/down.sh
git commit -qam down
say "the environment file" "$said" proctor run --no-progress
