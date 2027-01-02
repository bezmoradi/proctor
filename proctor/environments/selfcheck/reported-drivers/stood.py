import json
import os
import pathlib
import re
import shutil
import signal
import subprocess
import sys
import time

from sims import port
from talk import Driver, message, serve_http

tmp = pathlib.Path(sys.argv[1])
(tmp / "routes.yaml").write_text("version: 1\nroutes:\n  - { id: a, match: { method: POST, path: /a }, respond: { json: { ok: a } } }\n")
ROUTES = {"sim": "proctor-sim", "mode": "http", "version": "0", "sha256": "", "files": {}, "routes": [{"id": "a", "method": "POST", "path": "/a"}]}


def slow_reads(request, asked):
    if request.path.startswith("/__proctor/received"):
        time.sleep(4)
    return 200, {"Content-Type": "application/json"}, json.dumps(ROUTES).encode()


def leaves(request, asked):
    if request.path.startswith("/__proctor/received"):
        request.server.socket.close()
        time.sleep(4)
    return 200, {"Content-Type": "application/json"}, json.dumps(ROUTES).encode()


def told(text, at, *hidden):
    for value in (str(at), *hidden):
        text = text.replace(value, "X")
    return re.sub("in [0-9]+ms", "in N ms", text)


def read(what, name, policy, at, op, args, before=None):
    driver = Driver(name, policy, {"endpoint": f"http://127.0.0.1:{at}"}, {})
    if before:
        if "result" not in driver.call(op, args, deadline_ms=2000):
            print(what, "was silent before")
        before()
    began = time.monotonic()
    said = message(driver.call(op, args, deadline_ms=2000))
    took = time.monotonic() - began
    driver.end()
    print(f"{what}: {told(said, at)}")
    print("  in time:", took < 2.9)


def close(at, before):
    driver = Driver("fake", FAKE, {"endpoint": f"http://127.0.0.1:{at}"}, {})
    handle = driver.call("respond", {"route": "a", "answers": [{"status": 201}], "then": "keep"})["result"]["handle"]
    before()
    began = time.monotonic()
    answer = driver.ask("close", {"handle": handle})
    took = time.monotonic() - began
    driver.end()
    print(f"closing a handle of a stopped simulator: {told(message(answer), at, handle)}")
    print("  before Proctor gives up on it:", took < 10.9)


def halt(sim):
    os.kill(sim.pid, signal.SIGSTOP)
    os.waitpid(sim.pid, os.WUNTRACED)


def stopped(mode, options, check):
    at = port()
    sim = subprocess.Popen([shutil.which("proctor-sim"), mode, *options, "--addr", f"127.0.0.1:{at}"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    time.sleep(1)
    try:
        check(at, lambda: halt(sim))
    finally:
        sim.kill()
        sim.wait()


FAKE = {"mode": "http"}
ROUTE_FILE = ["--file", str(tmp / "routes.yaml")]
stopped("http", ROUTE_FILE, lambda at, stop: read("a stopped simulator", "fake", FAKE, at, "received", {}, stop))
stopped("otel", [], lambda at, stop: read("a stopped receiver", "otel", None, at, "spans", {"service": "shop"}, stop))
stopped("http", ROUTE_FILE, close)
read("one slow request", "fake", FAKE, serve_http(slow_reads), "received", {})
read("a simulator that ended", "fake", FAKE, serve_http(leaves), "received", {})
