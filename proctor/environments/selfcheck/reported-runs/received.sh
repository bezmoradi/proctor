#!/bin/sh
tmp=$(mktemp -d) || exit 9
script=$PWD/proctor/environments/selfcheck/reported-runs/received.py
. proctor/environments/selfcheck/review/lib.sh
repo received
cat >proctor/proctor.yaml <<'Y'
project: received
manifest: manifest.yaml
drivers: { cli: { official: cli, policy: { commands: { greet: { program: echo, args: [hello], kind: observe } } } } }
app_logs: { flush_wait: 10ms }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: a greeting
    steps: [{ id: greet, do: cli.run, with: { command: greet }, expect: { equal: { $.exit_code: 0, $.stdout_text: "hello\n" } } }]
Y
printf '#!/bin/sh\ncp "%s" "$PROCTOR_INSTANCE_DIR/binding.yaml"\n' "$tmp/binding.yaml" >proctor/env/up.sh
commit base
lines=5 say logs '^the receiver .*|^[A-Z_]+ +A-1|cannot read the application.*|^RESULT: [A-Z]+' python3 -I "$script" "$tmp/binding.yaml" proctor run --no-progress
