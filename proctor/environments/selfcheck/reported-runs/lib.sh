#!/bin/sh
. proctor/environments/selfcheck/review/lib.sh

config() {
	cat >proctor/proctor.yaml <<Y
project: reported-runs
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        look: { program: sh, args: [-c, 'echo \$1', look], kind: observe, targets: [items], extra_args: 1 }
${changes:-}
environment: { ${prepare:+prepare: env/prepare.sh, }up: env/up.sh, down: env/down.sh, instances: { max: 3 } }
Y
}

passing() {
	cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: A-1, name: one, steps: [{ id: s, do: cli.run, with: { command: look, args: [ok] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } } }] }
Y
}

until_there() {
	n=0
	until [ -e "$1" ]; do
		n=$((n + 1))
		if [ "$n" -gt 300 ]; then
			echo "no $1 after 30 seconds"
			exit 9
		fi
		sleep 0.1
	done
}

authoritative_binding() {
	mkdir .github
	printf '* @owner\n' >.github/CODEOWNERS
	echo program >"$tmp/app"
	printf '#!/bin/sh\nexec "$@"\n' >"$tmp/wrap.sh"
	chmod +x "$tmp/wrap.sh"
	sum=$(python3 -c 'import hashlib, sys; print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())' "$tmp/app")
	cat >proctor/env/up.sh <<S
#!/bin/sh
printf 'environment: review\nprograms: { app: { path: "$tmp/app", built_sha256: $sum } }\ndrivers: { cli: { wrapper: ["$tmp/wrap.sh"] } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
}
