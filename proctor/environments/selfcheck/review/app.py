import base64
import json
import os
import sys
import time
from http.server import BaseHTTPRequestHandler, HTTPServer

PORT_FILE, MODE = sys.argv[1], sys.argv[2]
signed_in = 0


def token():
    def part(value):
        return base64.urlsafe_b64encode(json.dumps(value).encode()).decode().rstrip("=")
    return ".".join([part({"alg": "none"}), part({"exp": int(time.time()) + 20, "n": signed_in}), "c2lnbmF0dXJlLXZhbHVl"])


class App(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, code, value):
        self.send(code, json.dumps(value).encode())

    def send(self, code, body):
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/broken":
            return self.send(404, b'{"id":1,')
        auth = self.headers.get("Authorization", "")
        if self.path != "/me":
            return self.reply(200, {"signed": auth != ""})
        for user in ("alice", "bob"):
            if user in auth:
                return self.reply(200, {"id": user})
        return self.reply(401, {})

    def do_POST(self):
        global signed_in
        signed_in += 1
        self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if MODE == "fail" or (MODE == "refresh" and signed_in > 1):
            return self.reply(500, {})
        return self.reply(201, {"token": token()})


server = HTTPServer(("127.0.0.1", 0), App)
with open(PORT_FILE + ".new", "w") as f:
    f.write(str(server.server_port))
os.rename(PORT_FILE + ".new", PORT_FILE)
server.serve_forever()
