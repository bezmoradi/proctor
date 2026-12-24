#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
bin=$(dirname "$(command -v proctor)")

sim() {
	cat >proctor/env/up.sh <<S
#!/bin/sh
d=\$PROCTOR_INSTANCE_DIR
"$bin/proctor-sim" $1 >"\$d/sim.log" 2>&1 &
echo \$! >"\$d/pid"
n=0
until grep -q ' version ' "\$d/sim.log"; do
	n=\$((n + 1))
	[ "\$n" -lt 100 ] || { cat "\$d/sim.log" >&2; exit 1; }
	sleep 0.1
done
p=\$(sed -n "s#.*http[: ][/]*127\\.0\\.0\\.1:\\([0-9][0-9]*\\).*#\\1#p" "\$d/sim.log" | head -n 1)
printf "environment: reported\ndrivers: { app: { base_url: \"http://127.0.0.1:\$p\", user_agent: proctor-selfcheck/0 }, vendor: { endpoint: \"http://127.0.0.1:\$p\" } }\n" >"\$d/binding.yaml"
S
	printf '#!/bin/sh\nkill "$(cat "$PROCTOR_INSTANCE_DIR/pid")"\n' >proctor/env/down.sh
}

vendor() {
	repo "$1"
	relations=
	for r in $3 $4; do
		relations="$relations{ act: { driver: app, target: /$r }, shows: [{ driver: vendor, target: routes }] }, "
	done
	mkdir -p proctor/environments/sims
	cat >proctor/environments/sims/v.yaml <<'Y'
version: 1
routes:
  - { id: a, match: { method: POST, path: /a }, respond: { json: { ok: a } } }
  - { id: b, match: { method: POST, path: /b }, respond: { json: { ok: b } } }
Y
	cat >proctor/proctor.yaml <<Y
project: reported-drivers
manifest: manifest.yaml
$2
drivers:
  app: { official: http, policy: { sim_target: true } }
  vendor: { official: fake, policy: { mode: http, file: environments/sims/v.yaml } }
relations: [${relations%, }]
environment: { up: env/up.sh, down: env/down.sh }
identities: { anonymous: { type: none } }
Y
	sim 'http --file proctor/environments/sims/v.yaml --addr 127.0.0.1:0'
}

scenario() {
	printf '  - id: %s\n    name: %s\n    steps:\n' "$1" "$2" >>proctor/specs/a.yaml
	sed 's/^/      /' >>proctor/specs/a.yaml
}
