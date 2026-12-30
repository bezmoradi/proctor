import base64, http.server, json, pathlib, re, shutil, signal, socket, socketserver, sys, threading, time

from sims import port, received, running, upgrade
from talk import Driver, message, serve

TRIES = 10
tmp = pathlib.Path(sys.argv[1])
late = threading.Event()


def outcomes(label, results):
    kinds = {}
    for result in results:
        text = re.sub(r"127\.0\.0\.1:\d+(->127\.0\.0\.1:\d+)?", "HOST", result).replace(str(tmp), "TMP")
        kinds[text] = kinds.get(text, 0) + 1
    for text, count in sorted(kinds.items()):
        print(f"{label}: {count}x {text}" if len(results) > 1 else f"{label}: {text}")


def start(name, policy, connection):
    driver = Driver(name, policy, connection, {})
    if "error" in driver.configured:
        sys.exit(f"{name}: {message(driver.configured)}")
    return driver


def cause(answer):
    if "error" in answer:
        return answer["error"]["data"]["cause"] + ", " + answer["error"]["message"].split(";")[0]
    return "answered " + json.dumps(answer["result"]["fact"], sort_keys=True)


def frame(kind, flags, stream, body=b""):
    return len(body).to_bytes(3, "big") + bytes([kind, flags]) + stream.to_bytes(4, "big") + body


def headers(**fields):
    pairs = [(name.replace("_", "-"), value) for name, value in fields.items()]
    return b"".join(b"\x00" + bytes([len(n)]) + n.encode() + bytes([len(v)]) + v.encode() for n, v in pairs)


STATUS = b"\x88"
GRPC = headers(content_type="application/grpc")
SENT = {
    "dies unanswered": [],
    "dies after its headers": [(1, 4, STATUS + GRPC)],
    "answers UNAVAILABLE": [(1, 5, STATUS + GRPC + headers(grpc_status="14", grpc_message="closed"))],
    "answers UNAVAILABLE after its headers": [(1, 4, STATUS + GRPC), (1, 5, headers(grpc_status="14", grpc_message="closed"))],
    "is a proxy that answers 503": [(1, 5, b"\x08\x03503")],
}

PROTO = 'syntax = "proto3";\npackage n.v1;\nservice Notes { rpc Add(Note) returns (Note); }\nmessage Note { string text = 1; }\n'


def grpc():
    for mode, answer in SENT.items():
        def talk(connection, stream):
            stream.read(24)
            connection.sendall(frame(4, 0, 0))
            while head := stream.read(9):
                size, kind, flags = int.from_bytes(head[:3], "big"), head[3], head[4]
                stream.read(size)
                if kind == 4 and not flags & 1:
                    connection.sendall(frame(4, 1, 0))
                if kind == 0 and flags & 1:
                    for sent, ends, body in answer:
                        connection.sendall(frame(sent, ends, int.from_bytes(head[5:], "big"), body))
                    if mode.startswith("dies"):
                        connection.shutdown(socket.SHUT_RDWR)
                        return

        policy = {"protos": ["notes.proto"], "proto_files": {"notes.proto": PROTO}, "methods": {"n.v1.Notes/Add": {"kind": "act", "targets": ["notes"]}}}
        results = []
        for _ in range(TRIES):
            driver = start("grpc", policy, {"target": f"127.0.0.1:{serve(talk)}", "plaintext": True, "user_agent": "selfcheck/1"})
            answered = driver.call("call", {"service": "n.v1.Notes", "method": "Add", "message": {"text": "a"}})
            fact = answered.get("result", {}).get("fact")
            results.append(f"answered {fact['code']}, {fact['message'].split(';')[0]}" if fact else cause(answered).split(":")[0])
            driver.end()
        outcomes(f"grpc, a server that {mode}", results)


def mcp():
    def talk(connection, stream):
        while stream.readline():
            size = 0
            while (field := stream.readline()) not in (b"\r\n", b""):
                if field.lower().startswith(b"content-length:"):
                    size = int(field.split(b":")[1])
            asked = json.loads(stream.read(size) or b"{}")
            if asked.get("method") == "initialize":
                body = json.dumps({"jsonrpc": "2.0", "id": asked["id"], "result": {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}}, "serverInfo": {"name": "notes", "version": "1"}}}).encode()
                connection.sendall(b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n" % len(body) + body)
            elif "id" not in asked:
                connection.sendall(b"HTTP/1.1 202 Accepted\r\nContent-Length: 0\r\n\r\n")
            else:
                connection.sendall(b'HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\ndata: {"jsonrpc": "2.0", "id"')
                late.wait(10)
                return

    driver = start("mcp", {}, {"base_url": f"http://127.0.0.1:{serve(talk)}", "user_agent": "selfcheck/1"})
    opened = driver.call("connect", {"path": "/"})
    outcomes("mcp, half a line until the deadline", [cause(driver.call("list_tools", {}, handle=opened["result"]["handle"], deadline_ms=2000))])
    driver.end()


def aws():
    def talk(connection, stream):
        while stream.readline() not in (b"\r\n", b""):
            pass
        connection.sendall(b'HTTP/1.1 200 OK\r\nContent-Length: 99\r\n\r\n{"half"')
        late.wait(10)

    driver = start("lambda", {"functions": {"pay": {"timeout": "1s"}}}, {"functions": {"pay": {"endpoint": f"http://127.0.0.1:{serve(talk)}"}}})
    outcomes("lambda, half an answer until the function's timeout", [cause(driver.call("invoke", {"function": "pay", "event": {}}, deadline_ms=20000))])
    driver.end()


def files():
    class Docker(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            body = json.dumps({"Id": "a" * 64, "Name": "/shop", "State": {"Running": True, "Status": "running"}, "Config": {"Image": "shop"}, "Mounts": []}).encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def do_HEAD(self):
            if ready.is_set():
                late.wait(10)
            self.send_response(200)
            self.send_header("X-Docker-Container-Path-Stat", base64.b64encode(json.dumps({"name": "home", "size": 0, "mode": 1 << 31 | 0o755, "linkTarget": ""}).encode()).decode())
            self.end_headers()

        def address_string(self):
            return "docker"

        def log_message(self, *said):
            pass

    class Socket(socketserver.ThreadingMixIn, socketserver.UnixStreamServer):
        daemon_threads = True

        def handle_error(self, request, address):
            pass

    ready = threading.Event()
    at = str(tmp / "docker.sock")
    server = Socket(at, Docker)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    driver = start("fs", {"roots": ["home"]}, {"container": {"name": "shop", "socket": at}, "roots": {"home": "/home"}, "repository": {"root": str(tmp)}})
    said = driver.ready()
    if "error" in said or not said["result"]["ready"]:
        print("fs isn't ready:", message(said))
    ready.set()
    outcomes("fs, a Docker that doesn't answer until the deadline", [cause(driver.call("read", {"root": "home", "path": "a"}, deadline_ms=700))])
    driver.end()


def stopped(mode, path, body):
    at = port()
    with running([shutil.which("proctor-sim"), mode, "--addr", f"127.0.0.1:{at}"], tmp, mode, at) as program:
        with socket.create_connection(("127.0.0.1", at)) as asking:
            asking.sendall(f"POST {path} HTTP/1.1\r\nHost: sim\r\nContent-Type: application/json\r\nContent-Length: {len(body)}\r\nExpect: 100-continue\r\n\r\n".encode())
            asking.recv(100)
            program.send_signal(signal.SIGTERM)
            while not refused(at):
                pass
            asking.sendall(body)
            answer = asking.recv(100).decode().partition("\r\n")[0]
            print(f"{mode}, a request it is reading when it is stopped: {answer or 'no answer'}")


LATER = [{"text": "late", "delay": "1m"}]
WAITS = {
    "while it waits for a message": {},
    "during the delay of its first frame": {"on_open": LATER},
    "during the delay of a reply": {"on_message": [{"match": {"text": "hi"}, "reply": LATER}]},
    "during the delay of its close": {"close": {"code": 4000, "delay": "1m"}},
}


def closed(behaviour):
    file, at = tmp / "ws.json", port()
    file.write_text(json.dumps({"version": 1, "routes": [{"id": "a", "match": {"path": "/a"}, **behaviour}]}))
    with running([shutil.which("proctor-sim"), "ws", "--file", str(file), "--addr", f"127.0.0.1:{at}"], tmp, "ws", at) as program:
        with socket.create_connection(("127.0.0.1", at)) as client:
            upgrade(client, at)
            client.sendall(b"\x81\x82" + bytes(4) + b"hi")
            while not (sessions := received(at)["entries"]) or not sessions[0]["text_frames"] or "on_message" in behaviour and not sessions[0]["matched"]:
                time.sleep(0.02)
            program.send_signal(signal.SIGTERM)
            frame = client.recv(100)
            client.sendall(b"\x88\x82" + bytes(4) + b"\x03\xe9")
            return f"close code {int.from_bytes(frame[2:4], 'big')}" if frame[:1] == b"\x88" else "cut without a close"
    return "the sim failed"


def refused(at):
    try:
        socket.create_connection(("127.0.0.1", at)).close()
    except OSError:
        return True
    return False


for part in grpc, mcp, aws, files:
    part()
late.set()
stopped("otel", "/v1/traces", b'{"resourceSpans": []}')
stopped("ses", "/v2/email/outbound-emails", b"{}")
for scripted, behaviour in WAITS.items():
    outcomes(f"ws, stopped {scripted}", [closed(behaviour) for _ in range(TRIES)])
