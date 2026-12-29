#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo long
cat >"$tmp/server.py" <<'P'
import http.server, sys


class Long(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body = b'{"text": "' + b"x" * 9000 + b'"}'
        self.send_response(500)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *said):
        pass


server = http.server.HTTPServer(("127.0.0.1", 0), Long)
with open(sys.argv[1], "w") as port:
    port.write(f"{server.server_port}\n")
server.serve_forever()
P
python3 -I "$tmp/server.py" "$tmp/port" &
server=$!
trap 'kill "$server"; wait "$server" 2>/dev/null; rm -rf "$tmp"' EXIT
until_there "$tmp/port"
until [ -s "$tmp/port" ]; do sleep 0.1; done
cat >proctor/env/up.sh <<S
#!/bin/sh
printf 'environment: review\ndrivers: { http: { base_url: "http://127.0.0.1:$(cat "$tmp/port")", user_agent: selfcheck/1 } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
cat >proctor/proctor.yaml <<'Y'
project: long
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers: { http: { official: http } }
identities: { anonymous: { type: none } }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: A-1, name: one, steps: [{ id: s, do: http.request, identity: anonymous, with: { method: GET, path: /long }, expect: { equal: { $.status: 200, $.body.text: short } } }] }
Y
commit base
proctor run --no-progress --json >"$tmp/run.json" 2>"$tmp/err"
echo "exit $?"
python3 -I - "$tmp/run.json" <<'P'
import json, re, sys

steps = json.load(open(sys.argv[1]))["scenarios"][0]["steps"]
said = {a["response"] for s in steps for a in s.get("assertions", []) if "response" in a}
print("response:", *(re.sub(r"x{10,}", "xx…", text) for text in said))
P
