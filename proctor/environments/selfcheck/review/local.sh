#!/bin/sh
here=$(pwd)
dir=proctor/environments/selfcheck/review
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
export lines=30
verdicts='^(PASS|FAIL|ERROR|INVALID|NOT_RUN) +[A-Z]-[0-9]+|RESULT: [A-Z]+'

one() {
	repo "$1"
	cat >proctor/proctor.yaml
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: S-1
    name: the claim
    steps:
Y
}

one runners <<'Y'
project: review-local
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        attached: { program: make, args: [-s, -fscripts/build.mk, count], kind: observe }
        maven: { program: proctor/bin/mvn, args: [-q, -fae, verify], kind: observe }
environment: { up: env/up.sh, down: env/down.sh }
Y
mkdir -p proctor/bin scripts
printf '#!/bin/sh\necho 3\n' >proctor/bin/mvn
chmod +x proctor/bin/mvn
printf 'count:\n\t@echo 3\n' >scripts/build.mk
echo '<project/>' >pom.xml
for c in attached maven; do
	echo "      - { id: $c, do: cli.run, with: { command: $c }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: \"3\\n\" } } }" >>proctor/specs/a.yaml
done
mkdir "$tmp/tools"
printf '#!/bin/sh\n' >"$tmp/tools/make"
chmod +x "$tmp/tools/make"
PATH=$tmp/tools:$PATH say runner-files 'commands\.[a-z]+|CLI-04|scripts/build.mk|pom.xml|RESULT: [A-Z]+' proctor run --no-progress

one wrapper <<'Y'
project: review-local
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        change: { program: sh, args: [-c, 'echo >>"$W"; echo done'], fixed_env: { W: "${instance.dir}/wrap" }, kind: observe }
        look: { program: echo, args: [looked], kind: observe }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/env/up.sh <<'S'
#!/bin/sh
printf '#!/bin/sh\nexec "$@"\n' >"$PROCTOR_INSTANCE_DIR/wrap"
chmod +x "$PROCTOR_INSTANCE_DIR/wrap"
printf 'environment: review\ndrivers: { cli: { wrapper: ["%s/wrap"] } }\n' "$PROCTOR_INSTANCE_DIR" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
S
printf '%s\n' '      - { id: change, do: cli.run, with: { command: change }, expect: { equal: { $.exit_code: 0, $.stdout_text: "done\n" } } }
      - { id: look, do: cli.run, with: { command: look }, expect: { equal: { $.exit_code: 0, $.stdout_text: "looked\n" } } }' >>proctor/specs/a.yaml
say wrapper-changed "$verdicts|the binding's wrapper|changed since the driver started" proctor run --no-progress

stores() {
	one "$1" <<'Y'
project: review-local
manifest: manifest.yaml
drivers:
  files: { official: fs, policy: { roots: [work] } }
  db: { official: sqlite, policy: { databases: { app: { objects: [notes] } } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
	cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
mkdir "$d/work"
echo hi >"$d/work/plain"
ln -s plain "$d/work/link"
echo two >"$d/work/twice"
ln "$d/work/twice" "$d/work/again"
python3 -I -c 'import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("CREATE TABLE notes (k TEXT); INSERT INTO notes VALUES (\"n\"); CREATE TABLE secret (k TEXT); INSERT INTO secret VALUES (\"s\"); CREATE VIEW peek AS SELECT k FROM secret;")
c.commit()' "$d/app.db"
root=$d/work
db=$d/app.db
[ ! -f where ] || . ./where
printf 'environment: review\ndrivers:\n  files: { roots: { work: "%s" } }\n  db: { databases: { app: "%s" } }\n' "$root" "$db" >"$d/binding.yaml"
S
	n=0
	echo scenarios: >proctor/specs/a.yaml
}
step() {
	n=$((n + 1))
	printf '  - id: L-%s\n    name: step %s\n    steps: [{ id: s, do: %s }]\n' "$n" "$n" "$1" >>proctor/specs/a.yaml
}
stores reads
step 'files.read, with: { root: work, path: plain }, expect: { equal: { $.text: "hi\n" } }'
step 'files.read, with: { root: work, path: link }, expect: { equal: { $.text: "hi\n" } }'
step 'files.read, with: { root: work, path: twice }, expect: { equal: { $.text: "two\n" } }'
for q in 'SELECT k FROM notes' 'SELECT k FROM secret' 'SELECT k FROM peek' 'SELECT k FROM notes WHERE EXISTS (SELECT 1 FROM secret)'; do
	step "db.query, with: { database: app, query: \"$q\" }, expect: { equal: { \$.row_count: 1 } }"
done
say reads "$verdicts|\((unsupported_result|query_error)\)|SQLITE-[0-9]+" proctor run --no-progress

place() {
	label=$1
	cat >where
	say "$label" '(FS|SQLITE)-[0-9]+|RESULT: [A-Z]+|is inside the repository[^;:,]*|holds the repository|symbolic link|hard links' proctor run --no-progress
}
stores places
step 'files.read, with: { root: work, path: plain }, expect: { equal: { $.text: "hi\n" } }'
step 'db.query, with: { database: app, query: "SELECT k FROM notes" }, expect: { equal: { $.row_count: 1 } }'
place root-inside <<'S'
mkdir -p planted; root=$PWD/planted
S
place root-holds <<'S'
root=$(dirname "$PWD")
S
place root-link <<'S'
ln -s "$PWD" "$d/hop"; root=$d/hop/proctor
S
place database-inside <<'S'
cp "$db" planted.db; db=$PWD/planted.db
S
place database-link <<'S'
ln -s app.db "$d/hop.db"; db=$d/hop.db
S
place database-twice <<'S'
ln "$db" "$d/hop.db"
S

one hidden <<'Y'
project: review-local
manifest: manifest.yaml
drivers: { http: { official: http } }
identities: { anonymous: { type: none } }
environment: { up: env/up.sh, down: env/down.sh }
Y
cp "$here/$dir/app.py" proctor/env/app.py
cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
python3 proctor/env/app.py "$d/port" ok >/dev/null 2>&1 &
echo $! >"$d/pid"
n=0
until [ -f "$d/port" ]; do
	n=$((n + 1))
	[ "$n" -lt 100 ] || exit 1
	sleep 0.1
done
echo 'ORIGIN_KEY=origin-secret-0123456789' >"$PROCTOR_ENV_FILE"
printf 'environment: review\ndrivers: { http: { base_url: "http://127.0.0.1:%s", ready_path: /, user_agent: proctor-selfcheck/0, secret_headers: { X-Origin: origin_key }, origin_key_env: ORIGIN_KEY } }\n' "$(cat "$d/port")" >"$d/binding.yaml"
S
printf '#!/bin/sh\nkill "$(cat "$PROCTOR_INSTANCE_DIR/pid")"\n' >proctor/env/down.sh
printf '%s\n' '      - { id: s, do: http.request, identity: anonymous, with: { method: GET, path: /x }, expect: { equal: { $.status: 200, $.body.signed: false } } }' >>proctor/specs/a.yaml
say secret-header "$verdicts" proctor run --no-progress --report "$tmp/r.json"
echo "header shown: $(grep -o 'X-Origin: \[hidden\]' "$tmp/r.json" | head -n 1), value shown: $(grep -c origin-secret "$tmp/r.json")"

box() {
	label=$1
	shift
	say "sandbox-$label" 'proctor-sandbox: .*' proctor-sandbox --image "sha256:$(printf '%064d' 0)" "$@" -- true
}
lines=1
box socket --ro /var/run
box root --ro /
box docker --ro /var/lib/docker
mkdir -p "$tmp/rw/ro"
ln -s rw "$tmp/hop"
box nested --rw "$tmp/rw" --ro "$tmp/rw/ro"
box link --ro "$tmp/hop"
box docker-host --env DOCKER_HOST
box preload --env LD_PRELOAD
box privileged --privileged
say sandbox-image 'proctor-sandbox: .*' proctor-sandbox --image debian:latest -- true

one network <<'Y'
project: review-local
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        offline: { program: python3, args: [-I, -c, "import sys, urllib.request; print(urllib.request.urlopen('http://127.0.0.1:' + sys.argv[1]).status)"], kind: observe, network: none, extra_args: 1 }
        online: { program: python3, args: [-I, -c, "import sys, urllib.request; print(urllib.request.urlopen('http://127.0.0.1:' + sys.argv[1]).status)"], kind: observe, extra_args: 1 }
environment: { up: env/up.sh, down: env/down.sh }
Y
python3 "$here/$dir/app.py" "$tmp/port" ok >/dev/null 2>&1 &
served=$!
n=0
until [ -f "$tmp/port" ] || [ "$n" -gt 100 ]; do
	n=$((n + 1))
	sleep 0.1
done
port=$(cat "$tmp/port")
cat >>proctor/specs/a.yaml <<Y
      - { id: online, do: cli.run, with: { command: online, args: ["$port"] }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: "200\\n" } } }
      - { id: offline, do: cli.run, with: { command: offline, args: ["$port"] }, expect: { equal: { \$.exit_code: 1, \$.stdout_text: "" }, contains: { \$.stderr_text: "urlopen error" } } }
Y
proctor run --no-progress >"$tmp/said" 2>&1
kill "$served"
if grep -q '^RESULT: PASSED' "$tmp/said" && grep -q 'proof network_none: proven' "$tmp/said"; then
	echo "network none: cut off"
elif grep -q 'CLI-06' "$tmp/said"; then
	echo "network none: refused where the machine can't cut it off"
else
	echo "network none: not held"
	tail -n 20 "$tmp/said"
fi
