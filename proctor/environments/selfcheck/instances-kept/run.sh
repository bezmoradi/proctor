#!/bin/sh
set -u
tmp=$(mktemp -d) || exit 9
trap 'rm -rf "$tmp"' EXIT
export TMPDIR="$tmp"

reuse() {
	c=proctor/environments/selfcheck/discover-observed/proctor.yaml
	proctor discover --reuse-instance 1 -c "$c" --no-progress --log off 2>&1
	echo "not kept: exit $?"
	proctor discover --reuse-instance 1 --down-timeout 3s -c "$c" --no-progress 2>&1
	echo "with a time limit: exit $?"
	proctor env up -c "$c" >/dev/null || exit 9
	proctor discover --reuse-instance 1 -c "$c" --no-progress 2>&1
	echo "kept: exit $?"
	proctor env status -c "$c"
	ls "$tmp/proctor-instances/discover-observed/01"
	proctor env down -c "$c"
}

checkout() {
	mkdir -p "$1/proctor/env" "$1/proctor/specs"
	cat >"$1/proctor/proctor.yaml" <<Y
project: instances-kept
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        wait: { program: sh, args: [-c, 'touch $tmp/waiting-$1; while [ -e $2 ]; do sleep 0.1; done; echo done'], kind: observe, targets: [items] }
environment: { up: env/up.sh, down: env/down.sh, instances: { max: 3 } }
Y
	cat >"$1/proctor/manifest.yaml" <<'Y'
specifications:
  - { id: items, path: specs/items.yaml }
Y
	cat >"$1/proctor/specs/items.yaml" <<'Y'
scenarios:
  - id: P-001
    name: it waits
    steps:
      - { id: wait, do: cli.run, with: { command: wait }, timeout: 30s, expect: { equal: { $.exit_code: 0, $.stdout_text: "done\n" } } }
Y
	cat >"$1/proctor/env/up.sh" <<Y
#!/bin/sh
printf 'environment: kept\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
Y
	printf '#!/bin/sh\nexit 0\n' >"$1/proctor/env/down.sh"
	chmod +x "$1/proctor/env/up.sh" "$1/proctor/env/down.sh"
	(cd "$1" && git init -q && git add -A && git -c user.name=selfcheck -c user.email=selfcheck@example.invalid -c commit.gpgsign=false commit -qm fixture) || exit 9
}

state() {
	echo "$1: $(cat "$tmp"/proctor-instances/instances-kept/checkouts/*/checkout | sed 's,.*/,,' | sort | tr '\n' ' ')"
}

checkouts() {
	cd "$tmp" || exit 9
	checkout one "$tmp/never"
	checkout two "$tmp/hold"
	checkout three "$tmp/never"
	(cd one && proctor run --no-progress >/dev/null) || exit 9
	touch "$tmp/hold"
	(cd two && proctor run --no-progress >/dev/null 2>&1) &
	i=0
	until [ -e "$tmp/waiting-two" ]; do
		i=$((i + 1))
		[ "$i" -lt 200 ] || exit 9
		sleep 0.1
	done
	rm -rf one
	mv two moved
	(cd three && proctor run --no-progress >/dev/null) || exit 9
	state "while a run is active"
	rm "$tmp/hold"
	wait
	(cd three && proctor run --no-progress >/dev/null) || exit 9
	state "after it"
}

"$1"
