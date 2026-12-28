import http.server
import json

KEPT = 64 << 10


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        key = self.headers["Authorization"].removeprefix("Bearer ")
        start = key[:9]
        invite = "made-up-invite"
        kind, body = {
            "/cut": ("text/plain", "x" * (KEPT - len(start)) + key + " and more"),
            "/whole": ("text/plain", "x" * (KEPT - len(start)) + start),
            "/invite": ("text/plain", "x" * (KEPT - 7) + invite + " and more"),
            "/own": ("application/json", json.dumps({"text": "ends in " + start, "text_truncated": True})),
        }[self.path]
        self.send_response(200)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        if self.path == "/invite":
            self.send_header("X-Invite", invite)
        self.end_headers()
        self.wfile.write(body.encode())

    def log_message(self, *args):
        pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
print(server.server_port, flush=True)
server.serve_forever()
