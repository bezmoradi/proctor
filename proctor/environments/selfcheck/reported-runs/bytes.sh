#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/lib.sh
repo bytes
cat >"$tmp/server.py" <<'P'
import http.server, sys

ANSWERS = {
    "/broken": b'{"name": "a\xffb"}',
    "/whole": '{"name": "a\\ufffdb \ufffd"}'.encode(),
    "/half": rb'{"name": "a\ud800b"}',
    "/half-key": rb'{"name": "a", "\udc00": 1}',
    "/pair": rb'{"name": "\ud83d\ude00 \\ud800"}',
    "/refused": b'{"error": "no such order", "errorCode": 7, "id": 1}',
}


class Bytes(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path not in ANSWERS:
            return self.send_error(404)
        body = ANSWERS[self.path]
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *said):
        pass


server = http.server.HTTPServer(("127.0.0.1", 0), Bytes)
with open(sys.argv[1], "w") as port:
    port.write(f"{server.server_port}\n")
server.serve_forever()
P
python3 -I "$tmp/server.py" "$tmp/port" &
server=$!
trap 'kill "$server"; wait "$server" 2>/dev/null; rm -rf "$tmp"' EXIT
until [ -s "$tmp/port" ]; do
	until_there "$tmp/port"
	sleep 0.1
done
cat >proctor/env/up.sh <<S
#!/bin/sh
printf 'environment: review\ndrivers: { http: { base_url: "http://127.0.0.1:$(cat "$tmp/port")", user_agent: selfcheck/1 } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
cat >proctor/proctor.yaml <<'Y'
project: bytes
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers: { http: { official: http } }
identities: { anonymous: { type: none } }
Y
get() { printf "%s\n" "  - { id: $1, name: $1, steps: [{ id: s, do: http.request, identity: anonymous, with: { method: GET, path: /$2 }, expect: { equal: { \$.status: 200, $3 }${4:+, absent: [$4]} } }] }"; }
{
	echo 'scenarios:'
	get BROKEN broken '$.body.name: "a\uFFFDb"'
	get WHOLE whole '$.body.name: "a\uFFFDb \uFFFD"'
	get HALF half '$.body.name: "a\uFFFDb"'
	get HALF-KEY half-key '$.body.name: a'
	get PAIR pair '$.body.name: "\U0001F600 \\ud800"'
	get MISTYPED refused '$.body.id: 1' '$.body.errors'
	get OTHER-CASE refused '$.body.id: 1' '$.body.error_code'
	get UNLIKE refused '$.body.id: 1' '$.body.password, $.body.ids'
} >proctor/specs/a.yaml
commit base
proctor run --no-progress --log off 2>&1 | grep -E '^(PASS|FAIL|INVALID|NOTE|RESULT)|equal'
echo "== --brief"
proctor run --brief --log off
echo "exit $?"
echo "== the JSON report"
proctor run --no-progress --log off --json 2>/dev/null | grep -A 1 '"kind": "absent"\|"note"' | grep -E 'target|note'
