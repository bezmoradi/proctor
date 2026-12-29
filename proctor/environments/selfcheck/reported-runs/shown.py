import http.server
import os
import sys
import time

place = sys.argv[1]


class App(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        second = "two" in self.headers.get("Authorization", "")
        if second and self.path == "/slow":
            time.sleep(3)
        body = b'{"id": "u1"}'
        self.send_response(500 if second and os.path.exists(place + "/broken") else 200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    do_POST = do_GET

    def log_message(self, *args):
        pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), App)
with open(place + "/port.new", "w") as f:
    f.write(str(server.server_port))
os.rename(place + "/port.new", place + "/port")
server.serve_forever()
