#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo long
cat >"$tmp/server.py" <<'P'
import http.server, json, sys


class Long(http.server.BaseHTTPRequestHandler):
    server_version = "long"
    sys_version = ""

    def do_GET(self):
        self.rfile.read(int(self.headers.get("Content-Length", 0)))
        if self.path == "/echoed":
            token = self.headers["Authorization"].removeprefix("Bearer ")
            body = json.dumps([token] * 100).encode()
        elif self.path[1:].isdigit():
            body = b'{"text": "' + b"x" * int(self.path[1:]) + b'"}'
        else:
            return self.send_error(404)
        self.send_response(500)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    do_POST = do_GET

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
printf 'environment: review\ndrivers: { http: { base_url: "http://127.0.0.1:$(cat "$tmp/port")", user_agent: selfcheck/1 } }\nidentities: { holder: { token_env: LONG_TOKEN } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
cat >proctor/proctor.yaml <<'Y'
project: long
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers: { http: { official: http } }
identities: { anonymous: { type: none }, holder: { type: bearer } }
Y
{
	echo 'scenarios:'
	for n in 3000 9000 200000; do
		echo "  - { id: A-$n, name: one, steps: [{ id: s, do: http.request, identity: anonymous, waive: { EXE-07: the server keeps nothing }, with: { method: POST, path: /$n, body: { text: \"\${fill($n)}\" } }, expect: { equal: { \$.status: 200, \$.body.text: short } } }] }"
	done
	echo '  - { id: A-echoed, name: one, steps: [{ id: s, do: http.request, identity: holder, with: { method: GET, path: /echoed }, expect: { equal: { $.status: 200, "$.body[0]": short } } }] }'
} >proctor/specs/a.yaml
LONG_TOKEN=$(python3 -c 'print("".join(f"part~{n:03}~" for n in range(98)) + "ok")')
export LONG_TOKEN
commit base
proctor run --no-progress --json >"$tmp/run.json" 2>"$tmp/err"
echo "exit $?"
python3 -I - "$tmp/run.json" <<'P'
import json, re, sys

for scenario in json.load(open(sys.argv[1]))["scenarios"]:
    step = scenario["steps"][0]
    texts = [a["response"] for a in step["assertions"] if "response" in a] + [step["evidence"][k] for k in ("request_excerpt", "response_excerpt")]
    for what, text in zip(("response", "request_excerpt", "response_excerpt"), texts):
        if scenario["id"] == "A-echoed":
            print(scenario["id"], what, "parts of the token left:", text.count("part~"), "ends:", text.strip().splitlines()[-1][-44:])
            continue
        print(scenario["id"], what, re.sub(r"x{10,}", lambda run: f"<{len(run[0])} x>", text[text.index("{"):]))
P
