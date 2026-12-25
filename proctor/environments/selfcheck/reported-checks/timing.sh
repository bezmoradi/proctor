#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh

repo timing
proctor-sim otel --addr 127.0.0.1:0 >"$tmp/otel.log" 2>&1 &
sim=$!
trap 'kill "$sim"; rm -rf "$tmp"' EXIT
tries=0
until port=$(sed -n 's/.*listening on http:\/\/127\.0\.0\.1:\([0-9][0-9]*\).*/\1/p' "$tmp/otel.log") && [ -n "$port" ]; do
	tries=$((tries + 1))
	[ "$tries" -le 100 ] || { cat "$tmp/otel.log"; exit 9; }
	sleep 0.1
done
cat >proctor/env/up.sh <<Y
#!/bin/sh
printf 'environment: timing\ndrivers: { otlp: { base_url: "http://127.0.0.1:$port", user_agent: selfcheck }, otel: { endpoint: "http://127.0.0.1:$port" } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
Y
cat >proctor/proctor.yaml <<Y
project: reported-timing
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  app:
    official: cli
    policy:
      commands:
        read: { program: sh, args: [-c, 'sleep "\$1"; echo ready', read], kind: observe, extra_args: 1 }
        token: { program: echo, args: ['{"token":"hunter2hunter2"}'], kind: observe }
        leak: { program: echo, args: ['session hunter2hunter2'], kind: observe }
        hold: { program: sh, args: [-c, 'until [ -e "$tmp/go" ]; do sleep 0.1; done; echo go'], kind: observe }
  otlp: { official: http, policy: { sim_target: true } }
  otel: { official: otel }
relations: [{ act: { driver: otlp, target: /v1/traces }, shows: [{ driver: otel, target: spans }] }]
identities: { anonymous: { type: none } }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: WRONG
    name: fails at once
    steps:
      - { id: read, do: app.run, with: { command: read, args: ["0"] }, expect: { equal: { $.exit_code: 0, $.stdout_text: "done\n" } } }
  - id: BROKEN
    name: can't be read
    steps:
      - { id: read, do: app.run, with: { command: read, args: ["9"] }, timeout: 500ms, expect: { equal: { $.exit_code: 0, $.stdout_text: "ready\n" } } }
  - id: LEAK
    name: fails on a value that only a later scenario shows to be secret
    steps:
      - { id: read, do: app.run, with: { command: leak }, expect: { equal: { $.exit_code: 0, $.stdout_text: "no session\n" } } }
  - id: SPAN
    name: finds a known secret in a span, under a key that only a later scenario shows to be secret
    steps:
      - { id: known, do: app.run, with: { command: read, args: ["0"] }, expect: { equal: { $.exit_code: 0 }, contains: { $.stdout_text: ready } }, save: { known: { from: $.stdout_text, capture: "(\\S+)", secret: true } } }
      - id: send
        do: otlp.request
        identity: anonymous
        with:
          method: POST
          path: /v1/traces
          headers: { Content-Type: application/json }
          body: { resourceSpans: [{ resource: { attributes: [{ key: service.name, value: { stringValue: "shop-${run.id}" } }] }, scopeSpans: [{ scope: { name: lib }, spans: [{ traceId: 7b8efff798038103d269b633813fc60c, spanId: eee19b7ec3c1b174, name: pay, kind: 2, startTimeUnixNano: "1700000000000000000", endTimeUnixNano: "1700000000100000000", attributes: [{ key: hunter2hunter2, value: { stringValue: "${known}" } }] }] }] }] }
        expect: { equal: { $.status: 200, "$.headers.content-type[0]": application/json } }
      - { id: spans, do: otel.spans, with: { service: "shop-${run.id}" }, eventually: { within: 5s, every: 100ms }, expect: { equal: { $.count: 1 } } }
  - id: TOKEN
    name: reads the secret
    steps:
      - { id: read, do: app.run, with: { command: token }, expect: { equal: { $.exit_code: 0 }, present: [$.stdout_json.token] } }
  - id: LATE
    name: the first answer comes after the window
    steps:
      - { id: read, do: app.run, with: { command: read, args: ["1.5"] }, eventually: { within: 1s, every: 500ms }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ready\n" } } }
  - id: THIN
    name: reads slower than every
    steps:
      - { id: read, do: app.run, with: { command: read, args: ["0.7"] }, consistently: { for: 2s, every: 100ms }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ready\n" } } }
  - id: STEADY
    name: every read in time
    steps:
      - { id: read, do: app.run, with: { command: read, args: ["0"] }, eventually: { within: 5s, every: 500ms }, expect: { equal: { $.exit_code: 0, $.stdout_text: "ready\n" } } }
  - id: HOLD
    name: waits for this check
    steps:
      - { id: hold, do: app.run, with: { command: hold }, timeout: 60s, expect: { equal: { $.exit_code: 0, $.stdout_text: "go\n" } } }
Y

proctor run --report "$tmp/report.json" >"$tmp/said" 2>"$tmp/progress" &
run=$!
tries=0
until grep -q ' STEADY' "$tmp/progress" || ! kill -0 "$run" 2>/dev/null; do
	tries=$((tries + 1))
	[ "$tries" -le 200 ] || { echo "the run never got there"; cat "$tmp/progress" "$tmp/said"; exit 9; }
	sleep 0.1
done
echo "while the run goes:"
grep -A1 -E '(FAIL|ERROR) ' "$tmp/progress" | grep 'cause:' | sed 's/^ *//'
touch "$tmp/go"
wait "$run"
echo "exit $?"
echo "the secret, while the run goes: $(grep -c hunter2 "$tmp/progress"), at the end: $(grep -c hunter2 "$tmp/said")"
grep -o 'got "session .*' "$tmp/said" | sort -u
grep -E 'after its window|fewer samples' "$tmp/said" | sed -E 's/after 1\.[5-9][0-9]*s of/after 1.5s or more of/; s/\([2-4] of 21/(a few of 21/'
grep -cE '"reason": "(late|thinned)"' "$tmp/report.json"
