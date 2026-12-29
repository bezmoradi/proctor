#!/bin/sh
: "${checks:?}"
. proctor/environments/selfcheck/reported-runs/lib.sh
unset CI GITHUB_ACTIONS
export HOME=$tmp/home
mkdir "$HOME" "$tmp/text" "$tmp/now"
python3 -I -B -c 'import sys; sys.path.insert(0, sys.argv[1]); import forms; forms.write_texts(sys.argv[2])' "$checks/reported-runs" "$tmp/text" || exit 9

says() { echo "if [ -s '$tmp/now/$1' ]; then cat \"$tmp/text/\$(cat '$tmp/now/$1')\"; exit 1; fi"; }

project() {
	repo "$1"
	{
		echo 'environment: review'
		echo 'secrets:'
		for text in "$tmp"/text/*; do echo "  k${text##*/}: { env: K${text##*/}_SECRET }"; done | sed 1d
	} >"$tmp/binding"
	cat >proctor/env/up.sh <<U
#!/bin/sh
d=\$PROCTOR_INSTANCE_DIR
: >"\$d/app.log"
printf 'APP_LOG_FILE=%s/app.log\n' "\$d" >"\$PROCTOR_ENV_FILE"
{ cat "$tmp/binding"; printf 'app_logs: { file: "%s/app.log" }\ndrivers: { cli: { APP_LOG_env: APP_LOG_FILE${wrapped:-} }${roots:-} }\n' "\$d"; } >"\$d/binding.yaml"
which=\$(cat which 2>/dev/null || echo 00)
if [ "\$which" != 00 ]; then cat "$tmp/text/\$which"; exit 1; fi
$(says up)
U
	{ echo '#!/bin/sh' && says down; } >proctor/env/down.sh
	{ echo '#!/bin/sh' && says prepare; } >proctor/env/prepare.sh
	chmod +x proctor/env/*.sh
	echo 00 >which
	cat >app.sh <<A
text=$tmp/text/\$2
case \$1 in
says) cat "\$text"; cat "\$text" >&2 ;;
logs) cat "\$text" >>"\$APP_LOG"; echo logged ;;
errs) python3 -I -c 'import json, sys; print(json.dumps({"level": "ERROR", "msg": open(sys.argv[1], newline="").read(), "item": "one"}))' "\$text" >>"\$APP_LOG"; echo logged ;;
item) python3 -I -c 'import json, sys; print(json.dumps({"level": "INFO", "msg": "fine", "item": open(sys.argv[1], newline="").read()}))' "\$text" >>"\$APP_LOG"; echo logged ;;
esac
A
	cat >proctor/proctor.yaml <<Y
project: $1
manifest: manifest.yaml
secrets: [$(cd "$tmp/text" && ls | sed '1d; s/^/k/' | paste -sd, -)]
drivers:
  cli:
    official: cli
    policy: { commands: { app: { program: sh, args: [app.sh], file_args: [], env: [APP_LOG], kind: observe, targets: [items], extra_args: 2 } } }
app_logs: { flush_wait: 10ms, unparsed: allow, approved: { fields: [item] } }
environment: { prepare: env/prepare.sh, up: env/up.sh, down: env/down.sh, instances: { max: 4 } }
Y
}

step() {
	echo "steps: [{ id: s, do: cli.run, with: { command: app, args: [$1, \"$2\"] }, expect: { $3 } }]"
}

forms() { (cd "$tmp/text" && ls | sed 1d); }
