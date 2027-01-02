import pathlib
import shutil
import sys
import threading
import time
import urllib.error
import urllib.request

from sims import port, running
from talk import Driver, message, serve, serve_http

WAIT = 11
LONG = 14000
NONE = 0
tmp = pathlib.Path(sys.argv[1])
ROUTES = "version: 1\nroutes:\n  - { id: a, match: { method: POST, path: /a }, respond: { json: { ok: a } } }\n"


def behind(target):
    def answer(request, asked):
        time.sleep(WAIT)
        sent = urllib.request.Request(f"http://127.0.0.1:{target}{request.path}", asked or None, {"Content-Type": "application/json"}, method=request.command)
        try:
            with urllib.request.urlopen(sent) as got:
                return got.status, {"Content-Type": "application/json"}, got.read()
        except urllib.error.HTTPError as refused:
            return refused.code, {}, refused.read()

    return serve_http(answer)


def at(port):
    return {"endpoint": f"http://127.0.0.1:{port}"}


def silent(connection, sent):
    while sent.read(1):
        pass


def asked(name, policy, op, args, connection, deadline, said):
    driver = Driver(name, policy, connection, {})
    if "error" in driver.configured:
        said.append(f"{name}: {message(driver.configured)}")
        return
    began = time.monotonic()
    answer = driver.call(op, args, deadline_ms=deadline)
    took = time.monotonic() - began
    driver.end()
    given = "a timeout of 14 s" if deadline else "no timeout"
    what = answer["error"]["message"].split(": it had the request")[0].split(":")[-1].strip() if "error" in answer else "answered"
    said.append(f"{name} with {given}: {what}, after {int(took)} s")


said = []
(tmp / "routes.yaml").write_text(ROUTES)
web, spans = port(), port()
sim = shutil.which("proctor-sim")
with running([sim, "http", "--file", str(tmp / "routes.yaml"), "--addr", f"127.0.0.1:{web}"], tmp, "http", web), running(
    [sim, "otel", "--addr", f"127.0.0.1:{spans}"], tmp, "otel", spans
):
    never = serve(silent)
    fake = ("fake", {"mode": "http"}, "received", {})
    otel = ("otel", None, "spans", {"service": "shop"})
    kafka = ("kafka", {"produce_topics": ["orders"]}, "produce", {"topic": "orders", "value": "x"}, {"bootstrap_servers": [f"127.0.0.1:{never}"]})
    cases = [(*fake, at(behind(web)), LONG), (*fake, at(never), NONE), (*otel, at(behind(spans)), LONG), (*otel, at(never), NONE), (*kafka, LONG), (*kafka, NONE)]
    threads = [threading.Thread(target=asked, args=(*case, said)) for case in cases]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()
print("\n".join(sorted(said)))
