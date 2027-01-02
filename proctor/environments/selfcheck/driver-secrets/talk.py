import http.server
import json
import re
import socket
import subprocess
import sys
import threading


class Driver:
    def __init__(self, name, policy, connection, secrets):
        self.program = subprocess.Popen(["proctor-driver-" + name], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
        self.ask("hello", {"protocol": 4, "core_version": "0"})
        self.configured = self.ask("configure", {"policy": policy, "connection": connection, "secrets": secrets})

    def ask(self, method, params):
        self.program.stdin.write(json.dumps({"jsonrpc": "2.0", "id": 1, "method": method, "params": params}) + "\n")
        self.program.stdin.flush()
        return json.loads(self.program.stdout.readline())

    def ready(self):
        return self.ask("ready", {})

    def call(self, op, args, credential=None, **more):
        return self.ask("call", {"op": op, "args": args, "credential": credential, "deadline_ms": 5000, **more})

    def end(self):
        self.program.stdin.close()
        self.program.wait()


def message(answer):
    if "error" in answer:
        return answer["error"]["message"]
    return answer["result"].get("detail") or json.dumps(answer["result"], sort_keys=True)


def show(label, answer):
    text = answer if isinstance(answer, str) else message(answer)
    print(f"{label}: " + re.sub(r"127\.0\.0\.1:\d{2,5}", "127.0.0.1:PORT", text))


def closed_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def serve(talk):
    listener = socket.create_server(("127.0.0.1", 0))

    def one(connection):
        with connection:
            try:
                talk(connection, connection.makefile("rb"))
            except OSError:
                pass

    def every():
        while True:
            threading.Thread(target=one, args=(listener.accept()[0],), daemon=True).start()

    threading.Thread(target=every, daemon=True).start()
    return listener.getsockname()[1]


def serve_http(answer):
    class Handler(http.server.BaseHTTPRequestHandler):
        def answered(self):
            asked = self.rfile.read(int(self.headers.get("Content-Length") or 0))
            status, headers, body = answer(self, asked)
            self.send_response(status)
            for name, value in {**headers, "Content-Length": str(len(body))}.items():
                self.send_header(name, value)
            self.end_headers()
            self.wfile.write(body)

        do_GET = do_POST = answered

        def log_message(self, *args):
            pass

    class Server(http.server.ThreadingHTTPServer):
        def handle_error(self, request, client_address):
            if not isinstance(sys.exc_info()[1], ConnectionError):
                super().handle_error(request, client_address)

    server = Server(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server.server_port


def serve_sqs(answer):
    def queue(request, asked):
        if request.headers["X-Amz-Target"].endswith("GetQueueUrl"):
            return 200, {}, json.dumps({"QueueUrl": f"http://{request.headers['Host']}/1/shop-jobs"}).encode()
        return 200, {}, json.dumps(answer(request, asked)).encode()

    return serve_http(queue)
