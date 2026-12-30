import http.server
import json
import os
import socket
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

DRIVER, APPLICATION = sys.argv[1:]
LONG = 64 * 1024


class Provider(http.server.BaseHTTPRequestHandler):
    seen = []

    def log_message(self, *_):
        pass

    def do_GET(self):
        self.seen.append(self.path)
        if self.path == "/readyz/redir":
            self.send_response(302)
            self.send_header("Location", "/admin")
            self.end_headers()
        elif self.path == "/readyz/slow":
            time.sleep(1.5)
        elif self.path == "/readyz/broken":
            self.wfile.write(b"not http\r\n\r\n")
        elif self.path.startswith("/readyz/long"):
            self.reply(200, b"x" * (LONG + int(self.path[-1])))
        elif self.path == "/userinfo":
            token = self.headers["Authorization"].removeprefix("Bearer ")
            status, body = {"good": (200, b'{"sub":"alice"}'), "refused": (401, b"{}"), "list": (200, b"[]"), "text": (200, b"no")}.get(token, (500, b"{}"))
            self.reply(status, body)
        else:
            self.reply(200, b"ok")

    def reply(self, status, body):
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


provider = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Provider)
threading.Thread(target=provider.serve_forever, daemon=True).start()
base = "http://127.0.0.1:%d" % provider.server_port
driver = subprocess.Popen([sys.executable, DRIVER], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)


def send(method, params):
    driver.stdin.write(json.dumps({"jsonrpc": "2.0", "id": 1, "method": method, "params": params}) + "\n")
    driver.stdin.flush()


def ask(method, params):
    send(method, params)
    return json.loads(driver.stdout.readline())


ask("hello", {"protocol": 4, "core_version": "0"})
ask("configure", {"policy": {"paths": ["/readyz"]}, "connection": {"base_url": base}, "secrets": {}})
for path in ["/readyz", "/readyz/../admin", "/readyz/%2e%2e/admin", "/readyz/a b", "/readyz/redir", "/readyz/slow", "/readyz/broken", "/readyz/long0", "/readyz/long1"]:
    checked = ask("validate", {"op": "get", "args": {"path": path}})["result"]["problems"]
    called = ask("call", {"op": "get", "args": {"path": path}, "deadline_ms": 500})
    said = "status %d" % called["result"]["fact"]["status"] if "result" in called else called["error"]["data"]["cause"]
    print("driver %s: %s, %s" % (path, checked[0]["rule"] if checked else "valid", said))
print("driver reached /admin:", "/admin" in Provider.seen)
before = Provider.seen.count("/readyz/slow")
send("call", {"op": "get", "args": {"path": "/readyz/slow"}, "deadline_ms": 5000})
for _ in range(100):
    if Provider.seen.count("/readyz/slow") > before:
        break
    time.sleep(0.05)
driver.stdin.close()
started = time.monotonic()
driver.wait()
print("driver ends with its input:", time.monotonic() - started < 0.8)

with open(APPLICATION) as text:
    source = text.read()
port = free_port()
app = subprocess.Popen([sys.executable, "-c", source.replace("8080", str(port))], env={**os.environ, "OIDC_ISSUER": base, "DATABASE_URL": "postgres://127.0.0.1:1/app"}, stderr=subprocess.DEVNULL)
try:
    for _ in range(100):
        try:
            socket.create_connection(("127.0.0.1", port), 1).close()
            break
        except OSError:
            time.sleep(0.1)

    def me(what, token):
        request = urllib.request.Request("http://127.0.0.1:%d/api/me" % port, headers={"Authorization": "Bearer " + token} if token else {})
        try:
            with urllib.request.urlopen(request, timeout=8) as response:
                print("app, %s: %d" % (what, response.status))
        except urllib.error.HTTPError as answer:
            print("app, %s: %d" % (what, answer.code))
        except OSError as failure:
            print("app, %s: %s" % (what, type(failure).__name__))

    me("a good token", "good")
    me("no token", "")
    me("a refused token", "refused")
    me("a provider that answers 500", "error")
    me("a provider that answers a list", "list")
    me("a provider that answers no JSON", "text")
    provider.shutdown()
    provider.server_close()
    me("a stopped provider", "good")
finally:
    app.kill()
    app.wait()
