#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo refs
printf 'services: { job: { image: "example.invalid/job:1" } }\n' >compose.yaml
cat >proctor/proctor.yaml <<'Y'
project: refs
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli: { official: cli, policy: { commands: { look: { program: echo, kind: observe, extra_args: 1 } } } }
  compose: { official: compose, policy: { jobs: { load: { service: job, kind: act, targets: [load], extra_args: 1 } } } }
  docker: { official: docker, policy: { scope: [{ label: app, value: refs }] } }
  dynamodb: { official: dynamodb, policy: { tables: { t: refs-table } } }
  fake: { official: fake, policy: { mode: http } }
  fs: { official: fs, policy: { roots: [r] } }
  http: { official: http }
  kafka: { official: kafka, policy: { read_topics: [t] } }
  mongodb: { official: mongodb, policy: { connections: { main: { database: refs, collections: [c] } } } }
  otel: { official: otel }
  postgres: { official: postgres, policy: { connections: { main: { schemas: [public], objects: [things] } } } }
  rabbitmq: { official: rabbitmq, policy: { publish_exchanges: [events] } }
  redis: { official: redis, policy: { keys: ["a:*"] } }
  sqs: { official: sqs, policy: { queues: { jobs: refs-jobs } } }
  totp: { official: totp }
  ws: { official: ws }
identities: { anonymous: { type: none } }
secrets: [key]
Y
steps() {
	cat <<Y
cli.run|{ command: look, args: ['$1'] }
compose.run|{ job: load, args: ['$1'] }
docker.containers|{ labels: { a: '$1' } }
dynamodb.get|{ table: t, key: { id: '$1' } }
fake.received|{ where: { \$.path: '$1' } }
fs.read|{ root: r, path: '$1' }
http.request|{ method: GET, path: '/$1' }
kafka.produce|{ topic: '$1', value: a }
mongodb.find|{ connection: main, collection: c, filter: { a: '$1' } }
otel.spans|{ service: '$1' }
postgres.query|{ connection: main, query: 'SELECT id FROM things WHERE id = \$1', args: ['$1'] }
rabbitmq.publish|{ exchange: events, routing_key: '$1', body: a }
redis.key|{ key: 'a:$1' }
sqs.send|{ queue: '$1', body: a }
totp.code|{ seed: '$1' }
ws.connect|{ path: '/$1' }
Y
}
cat >"$tmp/read.py" "$@" <<'P'
import json, sys

names = sys.argv[1:]
findings = json.load(sys.stdin)["report"]["findings"]
for n, name in enumerate(names, 1):
    about = {}
    for f in findings:
        op, _, rest = f["message"].removeprefix("scenario ").partition(f"-{n} ")
        if rest and "${" + name + "}" in rest:
            about.setdefault(op, []).append((f["rule"], rest))
    form = sorted({rest.split("${" + name + "}", 1)[1].split(";")[0].strip(": ") for said in about.values() for rule, rest in said if rule == "EXE-02"})
    print(f"${{{name}}} in {len(about)} drivers:", " | ".join(form))
    place = [op for op, said in about.items() if any(rule != "EXE-02" for rule, _ in said)]
    print("  its place refused by", len(place), "drivers; called unsupported by:", " ".join(sorted(op for op, said in about.items() if any("unsupported" in rest for _, rest in said))) or "none")
P
set -- 'fill(0)' 'fill(20000000)' secret.a-b
{
	echo 'scenarios:'
	n=0
	for ref in "$@"; do
		n=$((n + 1))
		steps "\${$ref}" | while IFS='|' read -r op with; do
			echo "  - { id: $op-$n, name: n, steps: [{ id: s, do: $op, identity: anonymous, with: $with, expect: { equal: { \$.exit_code: 0 } } }] }"
		done
	done
} >proctor/specs/a.yaml
proctor validate --json 2>"$tmp/err" >"$tmp/json"
cat "$tmp/err"
python3 -I "$tmp/read.py" "$@" <"$tmp/json"
