#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
export lines=80
pair() {
	p=$tmp/$1
	mkdir -p "$p/base/proctor/specs" "$p/base/proctor/env" "$p/base/proctor/environments/sims" || exit 9
	cd "$p/base" || exit 9
	printf 'specifications: [{ id: a, path: specs/a.yaml }]\n' >proctor/manifest.yaml
	printf '#!/bin/sh\n' >proctor/env/up.sh
	cp proctor/env/up.sh proctor/env/down.sh
	cat >proctor/proctor.yaml <<'Y'
project: review-diff
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  shell: { official: cli, policy: { commands: { check: { program: cat, args: [state.txt], kind: observe } } } }
Y
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: S-1
    name: the state
    steps:
      - { id: a, do: shell.run, with: { command: check }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }
Y
}

branch() {
	cp -R "$p/base" "$p/head" && cd "$p/head" || exit 9
}

change() {
	file=$1
	shift
	sed "$@" "$file" >"$tmp/changed" && mv "$tmp/changed" "$file" || exit 9
}

listed() {
	proctor diff --json --base-dir "$p/base" --head-dir "$p/head" >"$tmp/diff.json" 2>"$tmp/said"
	code=$?
	echo "$1: exit $code: $(grep -oE '"(kind|what|rule|name)": *"[a-z]+(_[a-z]+)+"|[0-9]+ weakenings?' "$tmp/diff.json" | sed 's/.*"\([a-z_]*\)"$/\1/' | sort | uniq -c | awk '{ printf "%s%s x%s", sep, $2, $1; sep = ", " }')"
}

pair reach
cat >proctor/proctor.yaml <<'Y'
project: review-diff
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  shell:
    official: cli
    policy:
      commands:
        n1: { program: sh, args: [-c, "true"], kind: observe, network: none }
        n2: { program: sh, args: [-c, "true"], kind: observe }
  cas: { official: cassandra, policy: { connections: { m: { tables: [k.a] }, n: { tables: [k.a, k.b], consistency: one } } } }
  red: { official: redis, policy: { keys: ['a:*'] } }
  dyn: { official: dynamodb, policy: { tables: { t: a } } }
  web: { official: http }
  box: { command: [a], image: x, operations: { w: act } }
identities: { al: { type: bearer }, bo: { type: bearer } }
redaction: { json_paths: [$.a], headers: [X] }
fixtures: { steps: [{ id: f1, do: web.request, with: { method: GET, path: /a } }, { id: f2, do: web.request, with: { method: GET, path: /a } }] }
Y
printf 'drivers: { web: { base_url: http://a } }\nidentities: { al: { token_env: A } }\n' >proctor/env/local.yaml
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: S-1
    name: the order
    expect_logs: [{ level: INFO, message: hi }, { level: INFO, message: gone }]
    steps:
      - { id: a, do: dyn.update, identity: al, with: { table: t, condition: { s: open } }, repeat: { times: 5, every: 1s }, expect: { equal: { $.status: 200 } } }
      - { id: b, do: dyn.delete, with: { table: t, condition: { s: 1 } }, expect: { equal: { $.status: 200 } } }
Y
branch
change proctor/proctor.yaml -e 's#env/up.sh#env/up2.sh#' -e 's/, network: none//' -e '/n2:/s/kind: observe/kind: observe, start: true/' \
	-e 's/m: { tables: \[k.a\] }, n: { tables: \[k.a, k.b\], consistency: one }/m: { tables: [k.a, k.b], consistency: one }, n: { tables: [k.a], consistency: all }/' \
	-e "s/\['a:\*'\]/['a:*', 'b:*']/" -e 's/web: { official: http }/web: { official: http, policy: { sim_target: true } }/' \
	-e "s/box: .*/box: { command: [b], operations: { w: compute } }/" -e 's/al: { type: bearer }, bo: { type: bearer }/al: { type: basic }, bo: { type: bearer, minted: true }/' \
	-e 's/\[\$.a\], headers: \[X\]/[$.a, $.b], headers: [X, Y]/' -e 's/{ id: f1, [^}]*} }, //'
change proctor/env/local.yaml -e 's#http://a#http://b#' -e 's/token_env: A/token_env: B/'
change proctor/manifest.yaml -e 's#path: specs/a.yaml#path: specs/a.yaml, split: scenarios#'
change proctor/specs/a.yaml -e 's/, { level: INFO, message: gone }//' -e 's/identity: al/identity: bo/' -e 's/s: open/s: closed/' -e 's/times: 5, every: 1s/times: 2, every: 2s/' -e '/id: b/s/, condition: { s: 1 } }/ }, repeat: { times: 2 }/'
listed reach

pair gates
mkdir -p .github proctor/approved app
echo '* @a' >.github/CODEOWNERS
echo 'one' >proctor/approved/S-1.transcript.yaml
echo 'one' >app/x
branch
echo '* @b' >.github/CODEOWNERS
echo 'two' >proctor/approved/S-1.transcript.yaml
echo 'two' >app/x
listed gates

pair coverage
echo 'dimensions: dimensions.yaml' >>proctor/proctor.yaml
cat >proctor/dimensions.yaml <<'Y'
version: 1
dimensions:
  role: [a, b]
  kind: [c, d]
sets:
  access: { columns: { r: role, k: kind }, mode: pairwise }
Y
branch
change proctor/dimensions.yaml -e 's/pairwise/each_value/'
listed coverage

pair mutants
echo 'mutation: { mutants: mutants.yaml }' >>proctor/proctor.yaml
printf -- '- id: M-1\n  title: t\n  killed_by: [S-1]\n  edits: [{ file: a.go, find: a, replace: b }]\n' >proctor/mutants.yaml
branch
cat >>proctor/specs/a.yaml <<'Y'
  - id: S-2
    name: another
    steps:
      - { id: a, do: shell.run, with: { command: check }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }
Y
listed mutants

pair sims
cat >proctor/environments/sims/idp.yaml <<'Y'
version: 1
clients:
  - { id: web, redirect_uris: [http://a/cb], scopes: [openid], pkce: required }
  - { id: c1, redirect_uris: [http://b] }
users:
  - { id: u1, claims: { role: user } }
  - { id: u2 }
lifetimes: { access_token: 5m, code: 1m }
Y
cat >proctor/environments/sims/r.yaml <<'Y'
version: 1
cors: { origins: ['*'] }
intercept: [a.com]
redact: { headers: [X] }
routes:
  - { id: r1, match: { method: GET, path: /a }, respond: { status: 200, json: { a: 1 } } }
  - { id: r2, match: { method: GET, path: /b }, respond: { status: 200 } }
Y
cat >>proctor/proctor.yaml <<'Y'
  bound: { official: fake, policy: { mode: http, file: environments/sims/r.yaml } }
  loose: { official: fake, policy: { mode: http } }
Y
branch
change proctor/environments/sims/idp.yaml -e 's/\[openid\], pkce: required/[openid, admin], pkce: optional/' -e 's/id: c1/id: c2/' -e 's/role: user/role: admin/' -e 's/id: u2/id: u3/' -e 's/5m, code: 1m/10m, code: 30s/'
change proctor/environments/sims/r.yaml -e '/^cors/d' -e '/^intercept/d' -e '/^redact/d' -e 's/id: r1/id: r1new/' -e 's#path: /b }#path: /b, query: { q: x } }#'
change proctor/proctor.yaml -e 's#mode: http, file: environments/sims/r.yaml#mode: HTTP#' -e 's#mode: http }#mode: http, file: environments/sims/r.yaml }#' -e 's/HTTP/http/'
listed sims

pair scopes
printf 'version: 1\nclients:\n  - id: web\n    redirect_uris: [http://a/cb]\nusers:\n  - { id: u1 }\n' >proctor/environments/sims/idp.yaml
branch
change proctor/environments/sims/idp.yaml -e 's/^    redirect.*/&, scopes/' -e 's/, scopes$//' -e '/redirect/s/$/\
    scopes: [openid, email]/'
listed scopes-limited

pair names
printf 'specifications: [{ id: a, path: environments/a.yaml }, { id: b, path: specs/b.spec }]\n' >proctor/manifest.yaml
sed 's/S-1/S-2/' proctor/specs/a.yaml >proctor/specs/b.spec
mv proctor/specs/a.yaml proctor/environments/a.yaml
branch
change proctor/environments/a.yaml -e 's/, \$.stdout_text: "ok\\n"//'
change proctor/specs/b.spec -e 's/, \$.stdout_text: "ok\\n"//'
listed spec-names

pair moved
branch
mv proctor/specs/a.yaml proctor/environments/a.yaml
change proctor/manifest.yaml -e 's#specs/a.yaml#environments/a.yaml#'
listed spec-moved

pair times
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: S-1
    name: the state
    steps:
      - { id: a, do: shell.run, with: { command: check }, eventually: { within: 5s }, expect: { equal: { $.exit_code: 0 } } }
      - { id: b, do: shell.run, with: { command: check }, expect: { equal: { $.exit_code: 0 } } }
      - { id: c, do: shell.run, with: { command: check }, eventually: { within: 5s }, expect: { equal: { $.exit_code: 0 } } }
Y
branch
change proctor/specs/a.yaml -e '/id: a/s/eventually: { within: 5s }/never: { for: 5s }/' -e '/id: b/s/, expect/, never: { for: 5s }, expect/' -e '/id: c/s/eventually: { within: 5s }/consistently: { for: 5s }/'
listed times

pair json
echo '{"version":1,"routes":[{"id":"r","match":{"method":"POST","path":"/pay","body":{"amount":5}},"respond":{"status":201}}]}' >proctor/environments/sims/r.json
echo '  pay: { official: fake, policy: { mode: http, file: environments/sims/r.json } }' >>proctor/proctor.yaml
branch
echo '{"version":1,"routes":[{"id":"r","match":{"method":"POST","path":"/pay"},"respond":{"status":200}}]}' >proctor/environments/sims/r.json
listed sim-json

pair gone
branch
rm proctor/proctor.yaml
listed no-configuration

pair covers
echo 'dimensions: dimensions.yaml' >>proctor/proctor.yaml
cat >proctor/specs/a.yaml <<'Y'
tables:
  - id: T-1
    name: t
    covers: s
    columns: [case, x]
    rows: [[T-1a, 1], [T-1b, 2]]
    do: shell.run
    with: { command: check }
    expect: { equal: { $.exit_code: 0, $.stdout_text: "${row.x}" } }
Y
echo 'dimensions: {}' >proctor/dimensions.yaml
branch
sed '/covers: s/d' proctor/specs/a.yaml >proctor/specs/b.yaml
rm proctor/specs/a.yaml
change proctor/manifest.yaml -e 's#specs/a.yaml#specs/b.yaml#'
listed covers-moved

repo tree
cat >proctor/proctor.yaml <<'Y'
project: review-tree
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
mutation: { mutants: mutants.yaml }
drivers:
  shell: { official: cli, policy: { commands: { check: { program: cat, args: [state.txt], kind: act, targets: [s] }, read: { program: echo, args: [ok], kind: observe, targets: [s] } } } }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: S-1
    name: the state
    steps:
      - { id: a, do: shell.run, waive: { EXE-07: "the text is the claim" }, with: { command: check }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }
      - { id: b, do: shell.run, with: { command: read }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }
Y
echo ok >state.txt
echo '/proctor/env/ignored.sh' >.gitignore
cat >proctor/mutants.yaml <<'Y'
- { id: M-1, title: one, edits: [{ file: state.txt, find: ok, replace: slow }] }
- { id: M-2, title: two, edits: [{ file: state.txt, find: ok, replace: bad }] }
Y
commit tree
cp proctor/specs/a.yaml "$tmp/spec"
change proctor/specs/a.yaml -e '/id: b/s/, \$.stdout_text: "ok\\n"//'
echo '#!/bin/sh' >proctor/env/new.sh
echo '#!/bin/sh' >proctor/env/ignored.sh
say working-tree 'assertion_removed|environment_script_changed|(new|ignored)\.sh' proctor diff --base HEAD --working-tree
say head-alone 'assertion_removed|environment_script_changed|(new|ignored)\.sh|0 weakenings' proctor diff --brief --base HEAD --head HEAD
cp "$tmp/spec" proctor/specs/a.yaml
rm proctor/env/new.sh
cat >proctor/env/up.sh <<'S'
#!/bin/sh
[ "$(cat state.txt)" != slow ] || sleep 20
printf 'environment: review\n' >"$PROCTOR_INSTANCE_DIR/binding.yaml"
S
say mutate-timeout 'M-[12] +[a-z_]+|(error|not_run|not run) +M-[12]|never after one that times out|RESULT: [A-Z]+' proctor mutate --keep-going --up-timeout 1s --no-progress
CI=true say mutate-ci 'runs in local mode only, never in CI' proctor mutate --no-progress
