#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo characters
cat >"$tmp/server.py" <<'P'
import http.server, json, sys

TEXTS = {"half": rb'"a\ud800b"', "broken": b'"a\xffb"', "json": rb'"{\"name\": \"a\\ud800b\"}"', "whole": rb'"\ud83d\ude00"'}


class Notes(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        asked = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if "id" not in asked:
            return self.answer(202, b"")
        result = json.dumps({"protocolVersion": "2025-11-25", "capabilities": {"tools": {}}, "serverInfo": {"name": "notes", "version": "1"}}).encode()
        if asked["method"] == "tools/call":
            result = b'{"content": [{"type": "text", "text": ' + TEXTS[asked["params"]["name"]] + b"}]}"
        self.answer(200, b'{"jsonrpc": "2.0", "id": ' + json.dumps(asked["id"]).encode() + b', "result": ' + result + b"}")

    def do_DELETE(self):
        self.answer(200, b"")

    def answer(self, status, body):
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *said):
        pass


server = http.server.HTTPServer(("127.0.0.1", 0), Notes)
with open(sys.argv[1], "w") as port:
    port.write(f"{server.server_port}\n")
server.serve_forever()
P
python3 -I "$tmp/server.py" "$tmp/port" &
running=$!
proctor-sim ses --addr 127.0.0.1:0 >"$tmp/ses" 2>&1 &
running="$running $!"
proctor-sim otel --addr 127.0.0.1:0 >"$tmp/otel" 2>&1 &
running="$running $!"
trap 'kill $running; wait 2>/dev/null; rm -rf "$tmp"' EXIT
address() { sed -n 's/.*\(127\.0\.0\.1:[0-9][0-9]*\).*/\1/p' "$1" | head -1; }
for _ in $(seq 100); do
	[ -s "$tmp/port" ] && [ -n "$(address "$tmp/ses")" ] && [ -n "$(address "$tmp/otel")" ] && break
	sleep 0.1
done
cat >proctor/env/up.sh <<S
#!/bin/sh
printf 'environment: review\ndrivers: { notes: { base_url: "http://127.0.0.1:$(cat "$tmp/port")", user_agent: selfcheck/1 }, sms: { file: "$tmp/sms.log" } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
cat >proctor/proctor.yaml <<'Y'
project: characters
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  notes:
    official: mcp
    policy:
      tools:
        half: { kind: observe, targets: [notes] }
        broken: { kind: observe, targets: [notes] }
        json: { kind: observe, targets: [notes] }
        whole: { kind: observe, targets: [notes] }
  sms: { official: fake, policy: { mode: custom } }
identities: { anonymous: { type: none } }
Y
call() {
	cat <<Y
  - id: $1
    name: $1
    steps:
      - { id: open, do: notes.connect, identity: anonymous, as: notes, with: { path: /mcp }, expect: { equal: { \$.connected: true } } }
      - { id: call, do: notes.call_tool, on: notes, with: { name: $2 }, expect: { equal: { \$.is_error: false, $3 } } }
Y
}
{
	echo 'scenarios:'
	call HALF half '$.text: "a\uFFFDb"'
	call BROKEN broken '$.text: "a\uFFFDb"'
	call TEXT json '$.json.name: "a\uFFFDb"'
	echo '  - { id: MESSAGE, name: MESSAGE, steps: [{ id: s, do: sms.received, with: {}, expect: { equal: { "$.entries[0].body.text": "a\uFFFDb" } } }] }'
	call WHOLE whole '$.text: "\U0001F600"'
} >proctor/specs/a.yaml
printf '{"to": "+1", "body": {"text": "a\\ud800b"}}\n' >"$tmp/sms.log"
commit base
echo "== an MCP server's answers, and a message of a fake"
proctor run --no-progress --log off --json 2>/dev/null >"$tmp/report.json"
python3 - "$tmp" <<'P'
import json, sys
folder = sys.argv[1]
for scenario in json.load(open(f"{folder}/report.json"))["scenarios"]:
    said = scenario["steps"][-1].get("message", "")
    print(f"{scenario['id']}: {scenario['result']} {said}".strip().replace(folder, "TMP"))
P
echo "== a mail for the SES simulator"
printf '{"FromEmailAddress": "a@example.test", "Destination": {"ToAddresses": ["b@example.test"]}, "Content": {"Simple": {"Subject": {"Data": "a\\ud800b"}, "Body": {"Text": {"Data": "b"}}}}}' >"$tmp/mail.json"
curl -sS -H 'Content-Type: application/json' -d @"$tmp/mail.json" "http://$(address "$tmp/ses")/v2/email/outbound-emails"
echo "== a log record for the telemetry receiver"
printf '{"resourceLogs": [{"scopeLogs": [{"logRecords": [{"body": {"stringValue": "a\377b"}}]}]}]}' >"$tmp/log.json"
curl -sS -H 'Content-Type: application/json' --data-binary @"$tmp/log.json" "http://$(address "$tmp/otel")/v1/logs"
