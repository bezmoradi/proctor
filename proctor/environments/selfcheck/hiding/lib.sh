#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

config() {
	repo "$1"
	cat >proctor/proctor.yaml <<Y
project: hiding
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        $2
$(cat)
environment: { up: env/up.sh, down: env/down.sh }
Y
}

with_log() {
	cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
: >"$d/app.log"
printf 'HIDING_LOG=%s/app.log\n' "$d" >"$PROCTOR_ENV_FILE"
printf 'environment: review\napp_logs: { file: "%s/app.log" }\ndrivers: { cli: { PROCTOR_LOG_env: HIDING_LOG } }\n' "$d" >"$d/binding.yaml"
S
}
