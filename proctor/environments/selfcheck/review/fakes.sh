#!/bin/sh
here=$(pwd)
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
python3 -B "$here/proctor/environments/selfcheck/review/fakes.py" "$(dirname "$(command -v proctor)")/proctor-sim" "$TMPDIR" 2>&1

repo broken
cat >proctor/proctor.yaml <<'Y'
project: review-broken
manifest: manifest.yaml
app_logs: { flush_wait: 50ms }
drivers:
  cli:
    official: cli
    policy:
      commands:
        write: { program: sh, args: [-c, 'echo "{\"level\":\"INFO\",\"msg\":\"ok\"}$1" >>"${instance.dir}/app.log"; echo written', write], kind: observe, extra_args: 1 }
environment: { up: env/up.sh, down: env/down.sh }
Y
printf '#!/bin/sh\n>"$PROCTOR_INSTANCE_DIR/app.log"\nprintf "environment: review\\napp_logs: { file: \\"%%s/app.log\\" }\\n" "$PROCTOR_INSTANCE_DIR" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' >proctor/env/up.sh
echo 'scenarios:' >proctor/specs/a.yaml
n=0
for after in '}' ' x' ' '; do
	n=$((n + 1))
	printf '  - { id: B-%s, name: b%s, steps: [{ id: s, do: cli.run, with: { command: write, args: ["%s"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "written\\n" } } }] }\n' "$n" "$n" "$after" >>proctor/specs/a.yaml
done
lines=6 say broken-line '^(PASS|FAIL|ERROR) +[A-Z]-[0-9]+|app_logs_[a-z]+|RESULT: [A-Z]+' proctor run --no-progress
