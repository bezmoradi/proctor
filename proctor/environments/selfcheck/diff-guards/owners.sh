#!/bin/sh
. proctor/environments/selfcheck/diff-guards/lib.sh
base <<'Y'
project: owners
manifest: manifest.yaml
protected_paths: [app/]
protected_owners: ["@lead", "@security"]
drivers:
  cli: { official: cli, policy: { commands: { ok: { program: echo, args: [hello], kind: observe } } } }
Y
edited another-owner
change proctor.yaml 's/"@security"/"@intern"/'
shown
edited owners-gone
change proctor.yaml '/^protected_owners/d'
shown
edited owners-empty
change proctor.yaml '/^protected_owners/s/\[.*/[]/'
shown
edited owners-not-a-list
change proctor.yaml '/^protected_owners/s/\[.*/"@lead"/'
shown
edited owners-in-another-order
change proctor.yaml 's/"@lead", "@security"/"@security", "@lead"/'
shown
