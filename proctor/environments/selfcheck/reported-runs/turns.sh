#!/bin/sh
. proctor/environments/selfcheck/reported-runs/lib.sh

turns() {
	repo "$1"
	first=${2:-value} rest=${3:--of-another}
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
      - { id: show, do: cli.run, with: { command: turn, args: [show] }, timeout: 40s, expect: { equal: { \$.exit_code: 0 }, contains: { \$.stdout_text: '$rest' } } }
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
	while [ "\$shower" != "\$PPID" ] && kill -0 "\$shower" 2>/dev/null; do again || exit 9; done
	sleep 0.5
	echo "\$part\$rest"
	;;
esac
S
}

took() {
	rm -f "$tmp/begun" "$tmp/shower"
	[ "$1" -gt 1 ] || : >"$tmp/begun"
}

shown() {
	for file; do
		echo "$file: $(grep -r -e "$first$rest" "$tmp/$file" | wc -l | tr -d ' ') lines show the value"
	done
}
