#!/bin/sh
. proctor/environments/selfcheck/diff-guards/lib.sh
base <<'Y'
project: bindings
manifest: manifest.yaml
drivers:
  cli: { official: cli, policy: { commands: { ok: { program: echo, args: [hello], kind: observe } } } }
  web: { official: http }
  api: { official: http }
identities: { alice: { type: bearer }, bob: { type: bearer } }
Y
cat >proctor/environments/local.yaml <<'Y'
environment: local
drivers:
  web: { base_url: "http://127.0.0.1:8080", user_agent: shop/1 }
identities:
  alice: { token_env: ALICE }
Y
edited known-driver-gets-a-target
change environments/local.yaml 's#^identities:#  api: { base_url: "http://127.0.0.1:9090" }\
&#'
shown
edited known-driver-loses-its-target
change environments/local.yaml '/web:/s/.*/  {}/'
shown
edited known-identity-gets-a-credential
change environments/local.yaml 's/ALICE }/&\
  bob: { token_env: ALICE }/'
shown
edited known-identity-loses-its-credential
change environments/local.yaml '/alice:/s/.*/  {}/'
shown
edited new-driver-and-identity
change environments/local.yaml -e 's#^identities:#  extra: { base_url: "http://127.0.0.1:9090" }\
&#' -e 's/ALICE }/&\
  carol: { token_env: CAROL }/'
change proctor.yaml -e 's/^  api:.*/&\
  extra: { official: http }/' -e 's/bob: { type: bearer }/&, carol: { type: bearer }/'
shown
edited driver-and-identity-removed
change environments/local.yaml -e '/web:/s/.*/  {}/' -e '/alice:/s/.*/  {}/'
change proctor.yaml -e '/^  web:/d' -e 's/alice: { type: bearer }, //'
shown
