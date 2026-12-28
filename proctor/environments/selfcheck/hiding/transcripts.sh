#!/bin/sh
. proctor/environments/selfcheck/hiding/lib.sh

config transcripts 'look: { program: sh, args: [proctor/env/look.sh], kind: observe, env: [PROCTOR_LOG] }' <<'Y'
app_logs:
  flush_wait: 10ms
  approved:
    fields: [item]
    scrub:
      - { name: order, pattern: "ord-[0-9]+" }
      - { name: port, pattern: ":[0-9]+", numbered: false }
transcripts:
  scrub:
    - { name: order, pattern: "ord-[0-9]+" }
    - { name: port, pattern: ":[0-9]+", numbered: false }
    - { name: note, path: $.stdout_json.note, pattern: "[0-9]+" }
    - { name: time, path: $.duration_ms, numbered: false }
    - { name: cpu_user, path: $.cpu_user_ms, numbered: false }
    - { name: cpu_system, path: $.cpu_system_ms, numbered: false }
    - { name: max_rss, path: $.max_rss_kib, numbered: false }
Y
cat >proctor/env/look.sh <<'S'
cat proctor/env/fact.json
printf '{"level":"INFO","msg":"ord-2 from ord-1 to ord-2","item":"abab ab cab at :81 and :82"}\n' >>"$PROCTOR_LOG"
S
cat >proctor/env/up.sh <<'S'
#!/bin/sh
d=$PROCTOR_INSTANCE_DIR
: >"$d/app.log"
printf 'HIDING_LOG=%s/app.log\n' "$d" >"$PROCTOR_ENV_FILE"
printf 'environment: review\napp_logs: { file: "%s/app.log" }\ndrivers: { cli: { PROCTOR_LOG_env: HIDING_LOG } }\n' "$d" >"$d/binding.yaml"
S
cat >proctor/env/fact.json <<'J'
{
  "short": "ab",
  "long": "wxyz",
  "alone": "ab",
  "between-marks": "(ab), ab-ab_ab",
  "in-a-word": "abc cab 1ab ab2",
  "twice-in-a-row": "abab",
  "three-in-a-row": "ababab ab",
  "beside-an-accent": "éab abé",
  "long-in-a-word": "awxyzwxyzb",
  "orders": ["ord-2", "ord-1 then ord-2"],
  "address": "host:80 and host:81",
  "note": "12 and 7 and 12",
  "other": "12"
}
J
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: KEEP-1
    name: what a transcript and a log keep
    transcript: true
    approved_log: true
    steps:
      - id: look
        do: cli.run
        with: { command: look }
        expect: { equal: { $.exit_code: 0, $.stdout_json.short: ab, $.stdout_json.long: wxyz } }
        save: { brief: $.stdout_json.short, whole: $.stdout_json.long }
Y
commit base
proctor run --no-progress --received "$tmp/received" >"$tmp/said" 2>&1
echo "exit $?"
cat "$tmp/received/a/KEEP-1.log" || cat "$tmp/said"
sed -n '/stdout_json/,/stdout_text/p' "$tmp"/received/a/KEEP-1.[!l]*
