#!/bin/sh
here=$(pwd)
dir=proctor/environments/selfcheck/review
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
bin=$(dirname "$(command -v proctor)")
export lines=12
verdicts='^(PASS|FAIL|ERROR|INVALID) +[A-Z]-[0-9]+|RESULT: [A-Z]+'

sim() {
	cat >"proctor/env/up.sh" <<S
#!/bin/sh
d=\$PROCTOR_INSTANCE_DIR
$2
"$bin/proctor-sim" $1 >"\$d/sim.log" 2>&1 &
echo \$! >"\$d/pid"
n=0
until grep -q ' version ' "\$d/sim.log"; do
	n=\$((n + 1))
	[ "\$n" -lt 100 ] || { cat "\$d/sim.log" >&2; exit 1; }
	sleep 0.1
done
port() { sed -n "s/.*\$1[: ][/]*127\\.0\\.0\\.1:\\([0-9][0-9]*\\).*/\\1/p" "\$d/sim.log" | head -n 1; }
$3
S
	printf '#!/bin/sh\nkill "$(cat "$PROCTOR_INSTANCE_DIR/pid")"\n' >proctor/env/down.sh
}

vendor() {
	repo "$1"
	mkdir -p proctor/environments/sims
	printf 'version: 1\nroutes:\n  - { id: login, match: { method: POST, path: /login }, respond: { json: { ok: true } } }\n' >proctor/environments/sims/v.yaml
	cat >proctor/proctor.yaml <<Y
project: review-sims
manifest: manifest.yaml
drivers:
  app: { official: http$2 }
  vendor: { official: fake, policy: { mode: http$3 } }
relations: [{ act: { driver: app, target: /login }, shows: [{ driver: vendor, target: routes }] }]
environment: { up: env/up.sh, down: env/down.sh }
identities: { anonymous: { type: none } }
Y
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: S-1
    name: a route the file doesn't have, in brackets
    steps:
      - { id: login, do: app.request, identity: anonymous, with: { method: POST, path: /login, body: { user: "${run.id}" } }, expect: { equal: { $.status: 200, $.body.ok: true } } }
      - { id: none, do: vendor.received, with: { where: { "$['route']": lgoin, $.body.user: "${run.id}" } }, expect: { equal: { $.count: 0 } } }
Y
	sim 'http --file "$file" --addr 127.0.0.1:0' "${4:-file=proctor/environments/sims/v.yaml}" 'p=$(port http)
printf "environment: review\ndrivers: { app: { base_url: \"http://127.0.0.1:$p\", user_agent: proctor-selfcheck/0 }, vendor: { endpoint: \"http://127.0.0.1:$p\" } }\n" >"$d/binding.yaml"'
}

allowed=', policy: { sim_target: true }'
file=', file: environments/sims/v.yaml'
vendor bracket "$allowed" "$file"
say bracket-route "$verdicts|FAKE-02: route .lgoin. is not in the sim" proctor run --no-progress
vendor target "" "$file"
say not-a-sim 'proof not_a_sim failed|SIM-02|RESULT: [A-Z]+' proctor run --no-progress
vendor edited "$allowed" "$file" 'file=$d/edited.yaml; sed "s/ok: true/ok: true, extra: 1/" proctor/environments/sims/v.yaml >"$file"'
say sim-file 'proof sim_file failed|SIM-01|RESULT: [A-Z]+' proctor run --no-progress
vendor authoritative "$allowed" ""
commit sims
say sims-authoritative 'drivers\.[a-z]+\.policy\.(sim_target|file)[^;,(]*|SIM-0[12]' proctor run --authoritative --base HEAD --report "$tmp/r.json"

repo oidc
mkdir -p proctor/environments/sims
cat >proctor/environments/sims/v.yaml <<'Y'
version: 1
clients: [{ id: web, redirect_uris: ["http://127.0.0.1/cb"], scopes: [openid, email] }]
users: [{ id: bob, claims: { email: bob@example.test } }]
Y
cat >proctor/proctor.yaml <<'Y'
project: review-oidc
manifest: manifest.yaml
drivers:
  auth: { official: http, policy: { sim_target: true } }
  idp: { official: fake, policy: { mode: oidc, file: environments/sims/v.yaml } }
relations:
  - { act: { driver: auth, target: /token }, shows: [{ driver: idp, target: clients }] }
  - { act: { driver: auth, target: /userinfo }, shows: [{ driver: idp, target: clients }] }
environment: { up: env/up.sh, down: env/down.sh }
identities: { anonymous: { type: none } }
Y
sim 'oidc --file proctor/environments/sims/v.yaml --addr 127.0.0.1:0' '' 'p=$(port http)
printf "environment: review\ndrivers: { auth: { base_url: \"http://127.0.0.1:$p\", user_agent: proctor-selfcheck/0 }, idp: { endpoint: \"http://127.0.0.1:$p\" } }\n" >"$d/binding.yaml"'
echo 'scenarios:' >proctor/specs/a.yaml
flow() {
	cat >>proctor/specs/a.yaml <<Y
  - id: $1
    name: $2
    steps:
      - { id: as-bob, do: idp.login, as: $4, with: { client: web, user: bob, claims: { sub: "bob-\${run.id}" } }, expect: { equal: { \$.active: true } }, save: { mark: \$.last_seq } }
      - id: authorize
        do: auth.request
        identity: anonymous
        with:
          method: GET
          path: /authorize
          query: { response_type: code, client_id: web, redirect_uri: "http://127.0.0.1/cb", scope: openid email, state: "s-\${run.id}", code_challenge: 8NuNZTopN29Fz7c4mBOoS7oPKdkMn8MYm2zwvYucWqA, code_challenge_method: S256 }
        expect: { equal: { \$.status: 302 }, matches: { "\$.headers.location[0]": "http://127.0.0.1/cb\\\\?.*state=s-\${run.id}.*" } }
        save: { code: { from: "\$.headers.location[0]", capture: "[?&]code=([^&]+)", secret: true } }
      - id: token
        do: auth.request
        identity: anonymous
        with:
          method: POST
          path: /token
          headers: { Content-Type: application/x-www-form-urlencoded }
          body_text: "grant_type=authorization_code&client_id=web&redirect_uri=http%3A%2F%2F127.0.0.1%2Fcb&code_verifier=drivers-pkce-verifier-$3-abcdefghijklmnop&code=\${code}"
Y
	cat >>proctor/specs/a.yaml
}
flow O-1 'a POSTed userinfo call leaks nothing' 0123456789 first <<'Y'
        expect: { equal: { $.status: 200, $.body.token_type: Bearer } }
        save: { access: { from: $.body.access_token, capture: "^(.+)$", secret: true } }
      - id: userinfo
        do: auth.request
        identity: anonymous
        with: { method: POST, path: /userinfo, headers: { Content-Type: application/x-www-form-urlencoded }, body_text: "access_token=${access}" }
        expect: { equal: { $.status: 200, $.body.sub: "bob-${run.id}" } }
      - { id: received, do: idp.received, with: { after: "${mark}", where: { $.client: web } }, expect: { equal: { $.count: 3 } } }
Y
flow O-2 'another PKCE verifier is refused' 9999999999 second <<'Y'
        expect: { equal: { $.status: 400, $.body.error: invalid_grant } }
      - { id: received, do: idp.received, with: { after: "${mark}", where: { $.client: web, $.endpoint: token } }, expect: { equal: { $.count: 1, "$.entries[0].status": 400 } } }
Y
say oidc "$verdicts|secret_sent_to_fake" proctor run --no-progress

repo mail
mkdir -p proctor/environments/sims proctor/bin
cp "$here/$dir/mail.py" proctor/bin/mail.py
cat >proctor/environments/sims/v.yaml <<'Y'
version: 1
users:
  - name: billing@example.test
    password_env: MPW
    addresses: [billing@example.test]
    messages: [{ folder: INBOX, from: "C <c@example.test>", to: [billing@example.test], subject: hello, text: body one }]
Y
cat >proctor/proctor.yaml <<'Y'
project: review-mail
manifest: manifest.yaml
drivers:
  app:
    official: cli
    policy:
      commands:
        clean: { program: python3, args: [proctor/bin/mail.py, clean], kind: act, targets: [mailbox], env: [MAIL_PASSWORD, CA, IMAP, SMTP] }
        send: { program: python3, args: [proctor/bin/mail.py, send], kind: act, targets: [mailbox], env: [MAIL_PASSWORD, CA, IMAP, SMTP] }
  mail: { official: fake, policy: { mode: mail, file: environments/sims/v.yaml } }
relations: [{ act: { driver: app, target: mailbox }, shows: [{ driver: mail, target: imap }, { driver: mail, target: smtp }] }]
environment: { up: env/up.sh, down: env/down.sh }
Y
sim 'mail --file proctor/environments/sims/v.yaml --smtp 127.0.0.1:0 --imaps 127.0.0.1:0 --control 127.0.0.1:0 --tls-name 127.0.0.1 --ca-out "$d/ca.pem"' 'export MPW=mail-password-1' 'printf "M_PW=%s\n" "$MPW" >"$PROCTOR_ENV_FILE"
printf "environment: review\ndrivers:\n  app: { MAIL_PASSWORD_env: M_PW, values: { CA: \"$d/ca.pem\", IMAP: \"$(port imaps)\", SMTP: \"$(port smtp)\" } }\n  mail: { endpoint: \"http://127.0.0.1:$(port http)\" }\n" >"$d/binding.yaml"'
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: M-1
    name: what the application did to the mailbox
    steps:
      - { id: mark, do: mail.received, expect: { present: [$.last_seq] }, save: { mark: $.last_seq } }
      - { id: clean, do: app.run, with: { command: clean }, expect: { equal: { $.exit_code: 0, $.stdout_text: "done\n" } } }
      - { id: store, do: mail.received, with: { after: "${mark}", where: { $.kind: imap, $.command: STORE } }, expect: { equal: { $.count: 1, "$.entries[0].command": UID STORE } } }
      - { id: expunge, do: mail.received, with: { after: "${mark}", where: { $.kind: imap, $.command: EXPUNGE } }, expect: { equal: { $.count: 1 } } }
  - id: M-2
    name: a message declared too large is a recorded refusal, and an address matches in any case
    steps:
      - { id: mark, do: mail.received, expect: { present: [$.last_seq] }, save: { mark: $.last_seq } }
      - { id: send, do: app.run, with: { command: send }, expect: { equal: { $.exit_code: 0, $.stdout_text: "552\ndone\n" } } }
      - { id: refused, do: mail.received, with: { after: "${mark}", where: { $.kind: refusal } }, expect: { equal: { $.count: 1, "$.entries[0].code": 552, "$.entries[0].stage": mail } } }
      - { id: sent, do: mail.received, with: { after: "${mark}", where: { $.kind: email, $.to: { contains: cust@example.test } } }, expect: { equal: { $.count: 1 } } }
Y
say mail "$verdicts|expected [^;]*got [^;]*" proctor run --no-progress
"$bin/proctor-sim" ses --addr 127.0.0.1:0 >"$tmp/ses.log" 2>&1 &
ses=$!
n=0
until grep -q 'listening on' "$tmp/ses.log" || [ "$n" -gt 100 ]; do
	n=$((n + 1))
	sleep 0.1
done
port=$(sed -n 's/.*http:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$tmp/ses.log" | head -n 1)
echo "ses reset: $(python3 -c 'import sys, urllib.request; print(urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:" + sys.argv[1] + "/__proctor/reset", method="POST")).status)' "$port" 2>&1 | tail -n 1)"
kill "$ses"
