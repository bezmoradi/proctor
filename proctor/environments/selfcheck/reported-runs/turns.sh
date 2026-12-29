#!/bin/sh
. proctor/environments/selfcheck/reported-runs/lib.sh

also_logs() {
	also='printf "{\"level\":\"INFO\",\"msg\":\"shown\",\"item\":\"%s\"}\n" "$part$rest" >>"$PROCTOR_LOG"'
}

turns() {
	repo "$1"
	first=${2:-value} rest=${3:--of-another}
	holds="contains: { \$.stdout_text: '$rest' }"
	cat >proctor/proctor.yaml <<Y
project: reported-turns
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        turn: { program: sh, args: [turn.sh], file_args: [], kind: observe, targets: [turn], extra_args: 1 }
${changes:-}
environment: { up: env/up.sh, down: env/down.sh, instances: { max: 2 } }
Y
	cat >proctor/manifest.yaml <<'Y'
specifications:
  - { id: shows, path: specs/shows.yaml }
  - { id: learns, path: specs/learns.yaml }
Y
	cat >proctor/specs/shows.yaml <<Y
scenarios:
  - id: SHOWS
    name: the answer holds a value
    ${keeps:-}
    steps:
      - { id: show, do: cli.run, with: { command: turn, args: [show] }, timeout: 40s, expect: { equal: { \$.exit_code: 0 }, ${claims:-$holds} } }
Y
	cat >proctor/specs/learns.yaml <<'Y'
scenarios:
  - id: LEARNS
    name: the value is a secret
    steps:
      - { id: begin, do: cli.run, with: { command: turn, args: [begin] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "begun\n" } } }
      - { id: learn, do: cli.run, with: { command: turn, args: [learn] }, timeout: 40s, expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: "[^\n]+\n" } }, save: { value: { from: $.stdout_text, capture: "([^\n]+)", secret: true } } }
Y
	cat >turn.sh <<S
part=$first
rest=$rest
n=0
again() {
	n=\$((n + 1))
	[ \$n -lt 300 ] && sleep 0.1
}
case \$1 in
begin)
	: >"$tmp/begun"
	echo begun
	;;
show)
	until [ -e "$tmp/begun" ]; do again || exit 9; done
	${also:-:}
	echo \$PPID >"$tmp/shower"
	echo "\$part\$rest"
	;;
learn)
	until [ -s "$tmp/shower" ]; do again || exit 9; done
	shower=\$(cat "$tmp/shower")
	if [ "\$shower" != "\$PPID" ]; then
		while kill -0 "\$shower" 2>/dev/null; do again || exit 9; done
		if [ -e "$tmp/downs-last" ]; then sleep 0.5; else until [ -e "$tmp/downed" ]; do again || exit 9; done; fi
	fi
	echo "\$part\$rest"
	;;
esac
S
	cat >proctor/env/down.sh <<S
#!/bin/sh
${stops:-:}
: >"$tmp/downed"
S
}

logged() {
	sed 's/extra_args: 1/env: [PROCTOR_LOG], &/' proctor/proctor.yaml >"$tmp/x" && cp "$tmp/x" proctor/proctor.yaml
	cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
: >"$d/app.log"
printf 'TURNS_LOG=%s/app.log\n' "$d" >"$PROCTOR_ENV_FILE"
printf 'environment: review\napp_logs: { file: "%s/app.log" }\ndrivers: { cli: { PROCTOR_LOG_env: TURNS_LOG } }\n' "$d" >"$d/binding.yaml"
S
}

took() {
	rm -f "$tmp/begun" "$tmp/shower" "$tmp/downed"
	[ "$1" -gt 1 ] || : >"$tmp/begun"
}

shown() {
	for file; do
		echo "$file: $(grep -r -e "$first$rest" "$tmp/$file" | wc -l | tr -d ' ') lines show the value"
	done
}
