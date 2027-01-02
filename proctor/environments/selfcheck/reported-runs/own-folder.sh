#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh

repo own-folder
echo one >app.txt
cat >proctor/env/prepare.sh <<X
#!/bin/sh
cp app.txt "\$PROCTOR_SHARED_DIR/built"
[ -z "\$(ls -A "\$PROCTOR_RUN_DIR")" ] && echo "the run's folder starts empty" >>"$tmp/notes"
cp app.txt "\$PROCTOR_RUN_DIR/built"
mkdir "\$PROCTOR_RUN_DIR/kept" && touch "\$PROCTOR_RUN_DIR/kept/file" && chmod 500 "\$PROCTOR_RUN_DIR/kept"
X
cat >proctor/env/up.sh <<X
#!/bin/sh
echo "environment: local" >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
echo "\$PROCTOR_RUN_DIR" >"$tmp/run.\$PROCTOR_INSTANCE"
echo "\$PROCTOR_SHARED_DIR" >"$tmp/shared"
X
printf '#!/bin/sh\necho "down gets: ${PROCTOR_RUN_DIR:-nothing}" >>"%s/notes"\n' "$tmp" >proctor/env/down.sh
chmod +x proctor/env/prepare.sh
cat >proctor/proctor.yaml <<Y
project: own-folder
manifest: manifest.yaml
environment: { prepare: env/prepare.sh, up: env/up.sh, down: env/down.sh, instances: { max: 2 } }
drivers:
  cli:
    official: cli
    policy:
      commands:
        built: { program: sh, args: [-c, 'if [ \$1 = 1 ]; then touch $tmp/held; until [ -e $tmp/go ]; do sleep 0.1; done; fi; echo the run folder holds \$(cat \$(cat $tmp/run.\$1)/built), the shared folder \$(cat \$(cat $tmp/shared)/built)', built], kind: observe, extra_args: 1 }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: FIRST, name: prepared before the change, steps: [{ id: see, do: cli.run, timeout: 50s, with: { command: built, args: ["1"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "the run folder holds one, the shared folder two\n" } } }] }
  - { id: SECOND, name: prepared after the change, steps: [{ id: see, do: cli.run, with: { command: built, args: ["2"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "the run folder holds two, the shared folder two\n" } } }] }
Y
commit base

proctor run --brief --no-progress --only FIRST >"$tmp/first.out" 2>"$tmp/first.err" &
first=$!
until_there "$tmp/held"
echo two >app.txt
export PROCTOR_RUN_DIR="$tmp/from-outside"
proctor run --brief --no-progress --only SECOND >"$tmp/second.out" 2>"$tmp/second.err"
echo "second run: exit $?"
touch "$tmp/go"
wait "$first"
echo "first run: exit $?"
proctor env up >"$tmp/up.out" 2>"$tmp/up.err"
echo "env up on the first number, whose folder held a read-only one: exit $?, and it holds $(cat "$(cat "$tmp/run.1")/built")"
proctor env down >"$tmp/down.out" 2>"$tmp/down.err"
echo "env down: exit $?"
repo reference
cat >proctor/proctor.yaml <<Y
project: reference
manifest: manifest.yaml
discovery: discovery.yaml
environment: { prepare: env/prepare.sh, up: env/up.sh, down: env/down.sh, instances: { max: 2 } }
drivers: { cli: { official: cli, policy: { commands: { shout: { program: sh, args: [-c, 'echo loud \$1', shout], kind: observe, extra_args: 1 } } } } }
Y
cat >proctor/discovery.yaml <<'Y'
version: 1
seeds: [1]
budget: { cases: 2, wall: 1m, shrink: 7 }
cases: [{ table: LOUD, domains: { n: { int: { min: 1, max: 9 } } } }]
differential: { reference: { environment_var: { BUILD: other } }, compare: [$.stdout_text], cases: [LOUD] }
Y
cat >proctor/specs/a.yaml <<'Y'
tables:
  - id: LOUD
    name: the answer
    steps: [{ id: read, do: cli.run, with: { command: shout, args: ["${row.n}"] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: loud } } }]
    columns: [case, n]
    rows: [[L-1, "1"]]
Y
printf '#!/bin/sh\necho built >"$PROCTOR_RUN_DIR/built"\n' >proctor/env/prepare.sh
printf '#!/bin/sh\nprintf "environment: here\\n" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\necho "instance $PROCTOR_INSTANCE, BUILD=${BUILD:-none}, finds $(cat "$PROCTOR_RUN_DIR/built")" >>"%s/found"\n' "$tmp" >proctor/env/up.sh
chmod +x proctor/env/prepare.sh
commit base
proctor env up >"$tmp/up.out" 2>"$tmp/up.err"
proctor discover --no-progress --reuse-instance 1 >"$tmp/discover.out" 2>"$tmp/discover.err"
echo "a campaign with a reference, on an instance kept up: exit $?"
proctor env down >"$tmp/down.out" 2>"$tmp/down.err"
sort "$tmp/found"
grep -hE '^(PROCTOR [A-Z]+:|ERROR|proctor env)' "$tmp"/*.out "$tmp"/*.err
sort "$tmp/notes" | uniq -c | sed 's/^ *//'
chmod -R u+w "$TMPDIR"
