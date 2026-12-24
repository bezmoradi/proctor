import http.server
import itertools
import threading

ORDER = itertools.count(1)
READY = threading.Barrier(3, timeout=5)


class Handler(http.server.BaseHTTPRequestHandler):
    def reply(self, body, cookie=None):
        data = body.encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/plain")
        self.send_header("Content-Length", str(len(data)))
        if cookie:
            self.send_header("Set-Cookie", cookie)
        self.end_headers()
        self.wfile.write(data)

    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length", 0)))
        self.reply("in", "session=s1; Path=/")

    def do_GET(self):
        sent = self.headers.get("Cookie", "none")
        if self.path.startswith("/race"):
            READY.wait()
            self.reply(sent, f"copy{next(ORDER)}=set; Path=/")
        else:
            self.reply("; ".join(sorted(sent.split("; "))))

    def log_message(self, *args):
        pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
print(server.server_port, flush=True)
server.serve_forever()
