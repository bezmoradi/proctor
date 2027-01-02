#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo far
cat >proctor/proctor.yaml <<'Y'
project: far
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  cli:
    official: cli
    policy:
      commands:
        quick: { program: sh, args: [-c, 'echo no'], kind: observe }
        slow: { program: sh, args: [-c, 'sleep 24; echo woke'], kind: observe }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: QUICK, name: fails, steps: [{ id: see, do: cli.run, with: { command: quick }, expect: { equal: { $.exit_code: 0, $.stdout_text: "yes\n" } } }] }
  - { id: SLOW, name: takes long, steps: [{ id: wait, do: cli.run, with: { command: slow }, timeout: 60s, expect: { equal: { $.exit_code: 0, $.stdout_text: "woke\n" } } }] }
Y
commit base
far() {
	mkdir "$tmp/t$#"
	HOME=$tmp TMPDIR=$tmp/t$# proctor run --brief --instances 1 "$@" 2>&1 >"$tmp/said$#" | sed -n 's/after [0-9]*s$/after N s/; / done, /p' >"$tmp/far$#"
	grep -o '^RESULT: .*scenarios' "$tmp/said$#" >>"$tmp/far$#"
}
far &
far --no-progress &
wait
echo "with --brief:"
cat "$tmp/far0"
echo "with --brief and --no-progress:"
cat "$tmp/far1"
