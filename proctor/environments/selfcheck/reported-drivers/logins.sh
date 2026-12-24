#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/lib.sh
repo logins
mkdir -p proctor/environments/sims
cat >proctor/environments/sims/v.yaml <<'Y'
version: 1
clients: [{ id: web, redirect_uris: ["http://127.0.0.1/cb"], scopes: [openid] }]
users: [{ id: ann }, { id: bob }, { id: eve }]
Y
cat >proctor/proctor.yaml <<'Y'
project: reported-drivers
manifest: manifest.yaml
drivers:
  app: { official: http, policy: { sim_target: true } }
  vendor: { official: fake, policy: { mode: oidc, file: environments/sims/v.yaml } }
environment: { up: env/up.sh, down: env/down.sh }
identities: { anonymous: { type: none } }
Y
sim 'oidc --file proctor/environments/sims/v.yaml --addr 127.0.0.1:0'

login() {
	echo "- { id: $1, do: vendor.login, as: $1, with: { client: web, user: $1, times: $2 }, expect: { equal: { \$.active: true } }, save: { $1_mark: \$.last_seq } }"
}

sign_in() {
	cat <<Y
- id: $1_signs_in
  do: app.request
  identity: anonymous
  with:
    method: GET
    path: /authorize
    query: { response_type: code, client_id: web, redirect_uri: "http://127.0.0.1/cb", scope: openid, state: "$1-\${run.id}", code_challenge: 8NuNZTopN29Fz7c4mBOoS7oPKdkMn8MYm2zwvYucWqA, code_challenge_method: S256 }
  expect: { equal: { \$.status: 302 } }
- id: $1_seen
  do: vendor.received
  with: { after: "\${$2_mark}", where: { \$.client: web, "\$.query.state[0]": "$1-\${run.id}" } }
  expect: { equal: { \$.count: 1, "\$.entries[0].user": $1 } }
Y
}

two() {
	echo 'scenarios:' >proctor/specs/a.yaml
	{
		login bob "$1"
		sign_in bob bob
		login eve 1
		sign_in eve eve
		sign_in ann eve
	} | scenario L-1 'bob, then eve, then the first user again'
	commit "$1"
	say "$2" 'FAKE-03: the login on client web would overlap the active login|PASS +L-1|RESULT: [A-Z]+' proctor run --no-progress
}
export lines=6
two 1 used-up
two 2 one-use-left
