#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
lines=6

repo identity
cat >proctor/proctor.yaml <<'Y'
project: review-identity
manifest: manifest.yaml
identities: { bob: { type: bearer } }
drivers:
  lite: { official: sqlite, policy: { databases: { main: { objects: [users] } } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
query() { printf "scenarios:\n  - { id: S-1, name: one, steps: [{ id: s, do: lite.query, with: { database: main, query: 'SELECT id FROM users WHERE id = ?', args: ['%s'] }, expect: { equal: { \$.row_count: 1 } } }] }\n" "$1" >proctor/specs/a.yaml; }
query '${bob.id}'
say "an identity's value in a query's args" 'HTTP-02.*|PASSED.*' proctor validate
query '${bob id}'
say 'an unknown reference in a query' 'unsupported reference.*' proctor validate

repo pipe
mkfifo "$tmp/ca.pem"
cat >proctor/proctor.yaml <<'Y'
project: review-pipe
manifest: manifest.yaml
drivers:
  store: { official: redis, policy: { keys: ["user:*"] } }
environment: { up: env/up.sh, down: env/down.sh }
Y
printf '#!/bin/sh\nprintf "environment: review\\ndrivers: { store: { address: \\"127.0.0.1:1\\", tls: true, ca_bundle: %s } }\\n" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' "$tmp/ca.pem" >proctor/env/up.sh
printf 'scenarios:\n  - { id: P-1, name: one, steps: [{ id: s, do: store.key, with: { key: "user:${run.id}" }, expect: { equal: { $.exists: false } } }] }\n' >proctor/specs/a.yaml
say 'a named pipe as ca_bundle' 'ca_bundle TMP[^;(]*|timeout[^;(]*' proctor run --no-progress

repo excerpt
port=$((20000 + $$ % 20000))
cat >"$tmp/sim.yaml" <<'Y'
version: 1
routes:
  - id: usage
    match: { method: GET, path: /usage }
    respond: { status: 200, json: { max_tokens: "1024", totalTokens: "77", secret_hits: [stripe], access_token: abcdefgh } }
Y
proctor-sim http --addr "127.0.0.1:$port" --file "$tmp/sim.yaml" >"$tmp/sim.log" 2>&1 &
sim=$!
n=0
until curl -s "http://127.0.0.1:$port/usage" >/dev/null || [ "$n" -gt 50 ]; do
	n=$((n + 1))
	sleep 0.1
done
cat >proctor/proctor.yaml <<'Y'
project: review-excerpt
manifest: manifest.yaml
identities: { nobody: { type: none } }
drivers: { http: { official: http, policy: { sim_target: true } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
printf '#!/bin/sh\nprintf "environment: review\\ndrivers: { http: { base_url: \\"http://127.0.0.1:%s\\", user_agent: review } }\\n" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' "$port" >proctor/env/up.sh
printf 'scenarios:\n  - { id: E-1, name: one, steps: [{ id: s, do: http.request, identity: nobody, with: { method: GET, path: /usage }, expect: { equal: { $.status: 200, $.body.max_tokens: "1" } } }] }\n' >proctor/specs/a.yaml
say "a failed step's excerpt" '(max_tokens|totalTokens|secret_hits|access_token)\\*": *(\[[^]]*\]|\\*"[^"]*")' sh -c 'proctor run --no-progress --report "$TMPDIR/r.json"; code=$?; cat "$TMPDIR/r.json"; exit $code'
kill "$sim" || cat "$tmp/sim.log"
