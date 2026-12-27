#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
printf 'program\n' >"$tmp/app"
app_sum=$( (sha256sum "$tmp/app" 2>/dev/null || shasum -a 256 "$tmp/app") | cut -d' ' -f1)
printf '#!/bin/sh\nexec "$@"\n' >"$tmp/wrap.sh"
chmod +x "$tmp/wrap.sh"

lab() {
	repo "$1"
	mkdir -p .github app/tools
	printf '* @owner\n' >.github/CODEOWNERS
	printf 'BEGIN { print "base" }\n' >app/tools/p.awk
	cat >proctor/proctor.yaml <<Y
project: review-inputs
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy:
      commands:
        gen: { program: awk, args: [$2, /dev/null], kind: observe }
Y
	cat >proctor/env/up.sh <<U
#!/bin/sh
printf 'environment: review\nprograms: { app: { path: "$tmp/app", built_sha256: $app_sum } }\ndrivers: { cli: { wrapper: ["$tmp/wrap.sh"] } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
U
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: the command runs
    steps: [{ id: gen, do: cli.run, with: { command: gen }, expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: "base\n|head\n" } } }]
Y
	commit base
}

rehearse() {
	say "$1" "$2" proctor run --authoritative --rehearse --base HEAD~1 --report "$tmp/r.json"
}

export lines=6
seen='INT-2[0-9]|app/tools/p.awk|RESULT: [A-Z]+'
lab attached -fapp/tools/p.awk
printf 'BEGIN { print "head" }\n' >app/tools/p.awk
commit head
rehearse attached "$seen"
echo n >README
commit other
rehearse attached-unchanged "$seen"

lab owners '-f, app/tools/p.awk'
printf '* @owner\n/docs\351/ @owner\n' >.github/CODEOWNERS
commit latin
echo n >README
commit head
rehearse owners-latin 'INT-25|line 2: the pattern .* isn.t valid UTF-8|panic|failed internally'

lab modules '-f, app/tools/p.awk'
{
	printf '# '
	head -c 70000 /dev/zero | tr '\0' x
	printf '\n[submodule "s"]\n\tpath = proctor/vendored\n\turl = https://example.invalid/s\n'
} >.gitmodules
say modules-long 'INT-13|a submodule here|RESULT: [A-Z]+|valid' proctor validate

lab output -fapp/tools/p.awk
sed 's/equal: { $.exit_code: 0 }, matches: .*/equal: { $.exit_code: 0, $.stdout_text: other } } }]/' proctor/specs/a.yaml >"$tmp/x" && cp "$tmp/x" proctor/specs/a.yaml
for flags in "--json" "--report $tmp/out.json" "--json --report $tmp/out.json"; do
	say "unwritten $(echo "$flags" | sed "s#$tmp#TMP#")" 'writing the [A-Za-z ]*output' to_full_file sh -c "proctor run --no-progress $flags"
	echo "unwritten: reported $(grep -c 'file too large' "$tmp/said") time by $(echo "$flags" | sed "s#$tmp#TMP#")"
done

mkfifo "$tmp/pipe"
say pipe-report "isn't a regular file" timeout 5 proctor report show A-1 "$tmp/pipe"

lab mutant -fapp/tools/p.awk
echo 'mutation: { mutants: mutants.yaml }' >>proctor/proctor.yaml
echo '- { id: M-1, title: another word, edits: [{ file: app/tools/p.awk, find: base, replace: "no" }] }' >"$tmp/mutants.yaml"
cp "$tmp/mutants.yaml" proctor/mutants.yaml
commit mutants
proctor mutate --no-progress --report "$tmp/mutate.json" >"$tmp/mutated" 2>&1 || cat "$tmp/mutated"
say pipe-coverage "isn't a regular file" timeout 5 proctor mutants html "$tmp/mutate.json" --out "$tmp/html" --coverage "$tmp/pipe"

repo header
cat >proctor/proctor.yaml <<'Y'
project: review-header
manifest: manifest.yaml
drivers: { http: { official: http } }
identities: { anonymous: { type: none } }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: H-1
    name: a header with a control character
    steps: [{ id: s, do: http.request, identity: anonymous, with: { method: GET, path: /x, headers: { X-Note: "a\x01b" } }, expect: { equal: { $.status: 200 } } }]
Y
say header 'header X-Note holds[^;]*|valid' proctor validate

repo unused
cat >proctor/proctor.yaml <<'Y'
project: review-unused
manifest: manifest.yaml
drivers:
  postgres: { official: postgres, policy: { connections: { read: { objects: [public.a] }, spare: { objects: [public.b] } } } }
  mysql: { official: mysql, policy: { connections: { read: { objects: [a] }, spare: { objects: [b] } } } }
  sqs: { official: sqs, policy: { queues: { jobs: jobs, held: held, spare: spare }, peek_hold: [held] } }
  dynamodb: { official: dynamodb, policy: { tables: { items: items, spare: spare } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: U-1
    name: some entries are used
    steps:
      - { id: p, do: postgres.query, with: { connection: read, query: SELECT 1 }, expect: { equal: { $.row_count: 1 } } }
      - { id: m, do: mysql.query, with: { connection: read, query: SELECT 1 }, expect: { equal: { $.row_count: 1 } } }
      - { id: q, do: sqs.peek, with: { queue: jobs }, expect: { length: { $.messages: 0 } } }
      - { id: h, do: sqs.depth, with: { queue: held }, expect: { equal: { $.visible: 0 } } }
      - { id: d, do: dynamodb.get, with: { table: items, key: { id: a } }, expect: { equal: { $.found: false } } }
Y
lines=9 say unused '[A-Z]+-0[0-9] |drivers.[a-z]+.policy: [a-z_.:]+ ?[a-z]*: no step|valid$' proctor validate
