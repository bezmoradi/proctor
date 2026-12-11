import datetime
import http.server
import json
import os
import sys

FILE = os.environ["SMS_FILE"]
open(FILE, "a").close()


class Handler(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        data = self.rfile.read(int(self.headers.get("content-length") or 0))
        record = {
            "at": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="milliseconds").replace("+00:00", "Z"),
            "to": f"POST {self.path}",
            "headers": {k.lower(): v for k, v in self.headers.items()},
            "body": json.loads(data) if data else None,
        }
        with open(FILE, "a") as f:
            f.write(json.dumps(record) + "\n")
        answer = b'{"queued":true}'
        self.send_response(202)
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(answer)))
        self.end_headers()
        self.wfile.write(answer)

    def log_message(self, *args):
        pass


http.server.HTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
