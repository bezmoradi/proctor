#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
export lines=20

repo comment
cat >proctor/proctor.yaml <<'Y'
project: review-comment
manifest: manifest.yaml
drivers:
  db: { official: postgres, policy: { connections: { shop: { schemas: [public], objects: [orders] } } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
query() {
	printf '  - { id: %s, name: %s, steps: [{ id: s, do: db.query, with: { connection: shop, query: "SELECT id FROM orders -- note%s" }, expect: { equal: { $.row_count: 0 } } }] }\n' "$1" "$1" "$2" >>proctor/specs/a.yaml
}
echo 'scenarios:' >proctor/specs/a.yaml
query Q-1 '\r FOR UPDATE'
query Q-2 '\n FOR UPDATE'
query Q-3 ' FOR UPDATE'
query Q-4 '\r LIMIT 1'
say comment-end 'scenario Q-[0-9]' proctor validate

repo lost
cat >proctor/proctor.yaml <<'Y'
project: review-lost
manifest: manifest.yaml
drivers:
  store: { official: dynamodb, policy: { tables: { items: real } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/env/up.sh <<S
#!/bin/sh
d=\$PROCTOR_INSTANCE_DIR
python3 "$here/proctor/environments/selfcheck/review/lostput.py" >"\$d/port" 2>"\$d/table.log" &
echo \$! >"\$d/pid"
n=0
until [ -s "\$d/port" ]; do
	n=\$((n + 1))
	[ "\$n" -lt 100 ] || { cat "\$d/table.log" >&2; exit 1; }
	sleep 0.1
done
printf 'K=review-key\nS=review-secret\n' >"\$PROCTOR_ENV_FILE"
printf 'environment: review\ndrivers: { store: { endpoint: "http://127.0.0.1:%s", region: us-east-1, access_key_env: K, secret_key_env: S } }\n' "\$(cat "\$d/port")" >"\$d/binding.yaml"
S
printf '#!/bin/sh\nkill "$(cat "$PROCTOR_INSTANCE_DIR/pid")"\n' >proctor/env/down.sh
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: L-1
    name: a put whose answer is lost
    steps:
      - { id: put, do: store.put, with: { table: items, item: { id: "a-${run.id}" } }, expect: { equal: { $.written: true } } }
      - { id: read, do: store.get, with: { table: items, key: { id: "a-${run.id}" } }, expect: { equal: { $.found: true } } }
Y
say lost-put 'ERROR +put .*|already exists|the table may hold the write even so|RESULT: [A-Z]+' proctor run --no-progress
