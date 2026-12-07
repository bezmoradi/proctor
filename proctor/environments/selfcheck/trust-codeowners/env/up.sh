#!/bin/sh
set -eu
dir=$PROCTOR_INSTANCE_DIR
printf 'environment: %s\n' "$PROCTOR_INSTANCE_NAME" >"$dir/binding.yaml"
repo() {
	r="$dir/$1"
	mkdir -p "$r/proctor/specs" "$r/proctor/env" "$r/.github"
	git -C "$r" init -q
	printf 'project: trust-codeowners-%s\nmanifest: manifest.yaml\nenvironment: { up: env/up.sh, down: env/down.sh }\ndrivers:\n  http: { official: http }\nidentities:\n  anonymous: { type: none }\n' "$1" >"$r/proctor/proctor.yaml"
	cat >"$r/proctor/env/up.sh" <<'SCRIPT'
#!/bin/sh
cat >"$PROCTOR_INSTANCE_DIR/binding.yaml" <<'YAML'
environment: trust-codeowners
drivers:
  http: { base_url: "http://127.0.0.1:9", user_agent: proctor-selfcheck/0, ready_path: /readyz }
YAML
SCRIPT
	printf '#!/bin/sh\n' >"$r/proctor/env/down.sh"
	chmod +x "$r/proctor/env/up.sh" "$r/proctor/env/down.sh"
	printf 'specifications:\n  - { id: a, path: specs/a.yaml }\n' >"$r/proctor/manifest.yaml"
	printf 'scenarios:\n  - id: A-001\n    name: the application answers\n    steps:\n      - id: ready\n        do: http.request\n        identity: anonymous\n        with: { method: GET, path: /readyz }\n        expect: { equal: { $.status: 200 } }\n' >"$r/proctor/specs/a.yaml"
	printf '%s\n' "$2" >"$r/.github/CODEOWNERS"
	git -C "$r" add -A
	git -C "$r" -c user.name=selfcheck -c user.email=selfcheck@example.invalid -c commit.gpgsign=false commit -qm base
	printf '      - id: again\n        do: http.request\n        identity: anonymous\n        with: { method: GET, path: /readyz }\n        expect: { equal: { $.status: 200 } }\n' >>"$r/proctor/specs/a.yaml"
	printf '# changed\n' >>"$r/proctor/proctor.yaml"
	git -C "$r" -c user.name=selfcheck -c user.email=selfcheck@example.invalid -c commit.gpgsign=false commit -qam head
}
repo dir '/proctor/* @owner
/.github/ @owner'
repo root '/* @owner
/.github/ @owner'
repo comment '/proctor/	# owner to be named
/.github/ @owner'
