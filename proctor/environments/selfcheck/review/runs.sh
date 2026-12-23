#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo runs
cat >proctor/proctor.yaml <<'Y'
project: review-runs
manifest: manifest.yaml
app_logs: { flush_wait: 50ms }
drivers:
  cli:
    official: cli
    policy:
      commands:
        x:
          program: sh
          args: [-c, 'D="${instance.dir}"; L="$D/app.log"; eval "$1"; echo ok', x]
          kind: observe
          extra_args: 1
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/env/up.sh <<'S'
#!/bin/sh
: >"$PROCTOR_INSTANCE_DIR/app.log"
printf 'environment: review\napp_logs: { file: "%s/app.log" }\n' "$PROCTOR_INSTANCE_DIR" >"$PROCTOR_INSTANCE_DIR/binding.yaml"
S

specs() {
	echo 'scenarios:' >proctor/specs/a.yaml
}

line() {
	cat >>proctor/specs/a.yaml <<Y
  - id: $1
    name: $1
    ${3:+expect_logs: [$3]}
    steps:
      - { id: s, do: cli.run, with: { command: x, args: ['$2'] }, expect: { equal: { \$.exit_code: 0, \$.stdout_text: "ok\n" } } }
Y
}

verdicts='^(PASS|FAIL|ERROR|INVALID|NOT_RUN) +[A-Z]-[0-9]+|^RESULT: [A-Z]+|unexpected [A-Z]+ "[^"]*"|the log file (was replaced|shrank below)'

specs
line L-1 'printf "%s" "{\"level\":\"ERROR\",\"msg\":\"cut\"}" >>"$L"'
line L-2 'printf "\n%s\n" "{\"level\":\"INFO\",\"msg\":\"fine\"}" >>"$L"'
line L-3 'printf "%s\n" "{\"level\":\"ERROR\",\"msg\":\"rotated\"}" >"$D/n"; mv "$D/n" "$L"'
line L-4 'printf "%s\n" "{\"level\":\"ERROR\",\"msg\":\"shrunk\"}" >"$L"'
lines=20 say log-lines "$verdicts" proctor run --no-progress
lines=20 say log-last-line "$verdicts" proctor run --no-progress --only L-1

cp proctor/proctor.yaml "$tmp/json.yaml"
sed 's/^app_logs:.*/app_logs: { flush_wait: 50ms, unparsed: allow }/' "$tmp/json.yaml" >proctor/proctor.yaml
specs
line P-1 'printf "%s\n" "panic: boom" "" "goroutine 1 [running]:" "main.main()" >>"$L"'
line P-2 'printf "%s\n" "fatal error: all goroutines are asleep" >>"$L"'
lines=20 say log-runtime "$verdicts" proctor run --no-progress

sed 's/^app_logs:.*/app_logs: { flush_wait: 50ms, format: logfmt }/' "$tmp/json.yaml" >proctor/proctor.yaml
specs
line F-1 'printf "%s\n" "time=2026-01-01T00:00:00Z level=ERROR msg=\"boom here\"" >>"$L"'
line F-2 'printf "%s\n" "time=2026-01-01T00:00:00Z level=ERROR msg=\"meant to be\"" >>"$L"' '{ level: ERROR, message: "meant to be" }'
lines=20 say log-logfmt "$verdicts" proctor run --no-progress

{
	cat "$tmp/json.yaml"
	cat <<'Y'
invariants:
  - id: slow
    do: cli.run
    with: { command: x, args: ['if [ -e "$D/once" ]; then rm -f "$L"; fi; : >"$D/once"'] }
    expect: { equal: { $.exit_code: 0, $.stdout_text: "ok\n" } }
Y
} >proctor/proctor.yaml
specs
line U-1 'true'
lines=20 say log-unread "$verdicts"'|^ERROR +application log: cannot read the application.s log after the last scenario' proctor run --no-progress

cat >proctor/proctor.yaml <<'Y'
project: review-runs
manifest: manifest.yaml
drivers:
  cli:
    official: cli
    policy:
      commands:
        tick:
          program: sh
          args: [-c, 'f="${instance.dir}/$1"; echo x >>"$f"; echo "n=$(wc -l <"$f" | tr -d " ")"', tick]
          kind: observe
          extra_args: 1
environment: { up: env/up.sh, down: env/down.sh }
Y
printf '#!/bin/sh\nprintf "environment: review\\n" >"$PROCTOR_INSTANCE_DIR/binding.yaml"\n' >proctor/env/up.sh
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: R-1
    name: the second repetition fails
    steps:
      - { id: s, do: cli.run, with: { command: tick, args: [r1] }, repeat: { times: 4 }, expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: "n=[134]\n" } } }
  - id: R-2
    name: the last fails, the only one judged
    steps:
      - { id: s, do: cli.run, with: { command: tick, args: [r2] }, repeat: { times: 3, check: last }, expect: { equal: { $.exit_code: 0, $.stdout_text: "n=2\n" } } }
  - id: R-3
    name: the last passes, the only one judged
    steps:
      - { id: s, do: cli.run, with: { command: tick, args: [r3] }, repeat: { times: 3, check: last }, expect: { equal: { $.exit_code: 0, $.stdout_text: "n=3\n" } } }
Y
lines=20 say repeat "$verdicts|repetition [0-9] of [0-9][^;]*" proctor run --no-progress
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: R-4
    name: forms repeat refuses
    steps:
      - { id: once, do: cli.run, with: { command: tick, args: [a] }, repeat: { times: 1 }, expect: { equal: { $.stdout_text: "n=1\n" } } }
      - { id: first, do: cli.run, with: { command: tick, args: [b] }, repeat: { times: 2, check: first }, expect: { equal: { $.stdout_text: "n=1\n" } } }
      - { id: timed, do: cli.run, with: { command: tick, args: [c] }, repeat: { times: 2 }, eventually: { within: 1s }, expect: { equal: { $.stdout_text: "n=1\n" } } }
Y
lines=20 say repeat-refused 'EXE-17[^:]*|steps\[[0-9]\] \([a-z]+\): .*' proctor validate

specs
line K-1 'true'
grep -v '^app_logs' "$tmp/json.yaml" >proctor/proctor.yaml
printf '{"result":"invalid","exit_code":3,"scenarios":[]}' >"$tmp/none.json"
say rerun-none 'holds no scenario results' proctor run --rerun-failed "$tmp/none.json"
printf '#!/bin/sh\nexit 3\n' >proctor/env/down.sh
say left-up 'down failed: exited 3|RESULT: [A-Z]+' proctor run --no-progress
printf '#!/bin/sh\necho cannot stop >&2\nexit 5\n' >proctor/env/down.sh
lines=9 say recovered 'the last run here never ran down, so down ran first: exited 5|cannot stop' proctor run --no-progress
printf '#!/bin/sh\n' >proctor/env/down.sh
lines=9 say recovered-ok 'the last run here never ran down, so down ran first: ok|RESULT: [A-Z]+' proctor run --no-progress
proctor env up >/dev/null 2>&1
kept=$TMPDIR/proctor-instances/review-runs/01/kept.json
cp "$kept" "$tmp/kept"
echo '{' >"$kept"
say down-unread "instance 1 is kept up, but its record can't be read, so whether this checkout started it is unknown" proctor env down
cp "$tmp/kept" "$kept"
say down-read 'down ok' proctor env down
