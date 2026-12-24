#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/lib.sh
repo oidc
mkdir -p proctor/environments/sims
file() {
	cat >proctor/environments/sims/v.yaml <<Y
version: 1
$1
clients: [{ id: web, redirect_uris: ["http://127.0.0.1/cb"], scopes: [openid] }]
users: [{ id: bob }]
Y
}
cat >proctor/proctor.yaml <<'Y'
project: reported-drivers
manifest: manifest.yaml
drivers:
  app: { official: http, policy: { sim_target: true } }
  vendor: { official: fake, policy: { mode: oidc, file: environments/sims/v.yaml } }
relations: [{ act: { driver: app, target: /token }, shows: [{ driver: vendor, target: clients }] }]
environment: { up: env/up.sh, down: env/down.sh }
identities: { anonymous: { type: none } }
Y
sim 'oidc --file proctor/environments/sims/v.yaml --addr 127.0.0.1:0'
cat >proctor/claims.py <<'P'
import base64, json, sys, urllib.error, urllib.parse, urllib.request

base = sys.argv[1]


class Stay(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


query = {"response_type": "code", "client_id": "web", "redirect_uri": "http://127.0.0.1/cb", "scope": "openid", "state": "s", "code_challenge": "8NuNZTopN29Fz7c4mBOoS7oPKdkMn8MYm2zwvYucWqA", "code_challenge_method": "S256"}
try:
    urllib.request.build_opener(Stay).open(base + "/authorize?" + urllib.parse.urlencode(query))
except urllib.error.HTTPError as answer:
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(answer.headers["Location"]).query)["code"][0]
form = {"grant_type": "authorization_code", "client_id": "web", "redirect_uri": "http://127.0.0.1/cb", "code_verifier": "drivers-pkce-verifier-0123456789-abcdefghijklmnop", "code": code}
tokens = json.load(urllib.request.urlopen(base + "/token", urllib.parse.urlencode(form).encode()))
for name in ("id_token", "access_token"):
    part = tokens[name].split(".")[1]
    claims = json.loads(base64.urlsafe_b64decode(part + "=" * (-len(part) % 4)))
    print(name, "has auth_time:", "auth_time" in claims, "iat:", "iat" in claims)
listed = json.load(urllib.request.urlopen(base + "/.well-known/openid-configuration"))["claims_supported"]
print("claims_supported has auth_time:", "auth_time" in listed)
P

tokens() {
	echo "== $1"
	mkdir "$tmp/i"
	PROCTOR_INSTANCE_DIR=$tmp/i sh proctor/env/up.sh || { echo "the sim didn't start: $(grep -o 'auth_time.*' "$tmp/i/sim.log" | head -n 1)"; rm -rf "$tmp/i"; return; }
	python3 proctor/claims.py "$(sed -n 's/.*base_url: "\([^"]*\)".*/\1/p' "$tmp/i/binding.yaml")" 2>&1 | tail -n 3
	PROCTOR_INSTANCE_DIR=$tmp/i sh proctor/env/down.sh
	rm -rf "$tmp/i"
}
echo 'scenarios:' >proctor/specs/a.yaml
scenario O-1 'the sim answers' <<'Y'
- { id: read, do: vendor.received, expect: { present: [$.last_seq] } }
Y
file ''
commit base
tokens given
file 'auth_time: "no"'
tokens text
file 'auth_time:'
tokens empty
file 'auth_time: false'
tokens left-out
commit off
export lines=12
say diff 'sim_auth_time_changed|auth_time (sent|left out)|not_analysed' proctor diff --base HEAD~1 --head HEAD
