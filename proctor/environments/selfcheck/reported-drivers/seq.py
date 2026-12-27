import base64, json, smtplib, socket, ssl, subprocess, sys, tempfile, time, urllib.error, urllib.parse, urllib.request

sim, folder = sys.argv[1], tempfile.mkdtemp(dir=sys.argv[2])


def port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def ask(url, body=None, kind="application/json"):
    try:
        with urllib.request.urlopen(urllib.request.Request(url, body, {"Content-Type": kind} if body else {})) as answer:
            return answer.read()
    except urllib.error.HTTPError:
        return b""


def http(at):
    ask(f"http://127.0.0.1:{at}/a")


def oidc(at):
    ask(f"http://127.0.0.1:{at}/token", b"grant_type=none", "application/x-www-form-urlencoded")


def mcp(at):
    ask(f"http://127.0.0.1:{at}/mcp", b'{"jsonrpc":"2.0","id":1,"method":"ping"}')


def ses(at):
    mail = {"FromEmailAddress": "a@example.com", "Destination": {"ToAddresses": ["b@example.com"]}, "Content": {"Simple": {"Subject": {"Data": "s"}, "Body": {"Text": {"Data": "t"}}}}}
    ask(f"http://127.0.0.1:{at}/v2/email/outbound-emails", json.dumps(mail).encode())


def ws(at):
    with socket.create_connection(("127.0.0.1", at)) as s:
        s.sendall(f"GET /a HTTP/1.1\r\nHost: 127.0.0.1:{at}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: {base64.b64encode(bytes(16)).decode()}\r\nSec-WebSocket-Version: 13\r\n\r\n".encode())
        s.recv(4096)


def grpc(at):
    def frame(kind, flags, stream, payload):
        return len(payload).to_bytes(3, "big") + bytes([kind, flags]) + stream.to_bytes(4, "big") + payload

    names = {":method": "POST", ":scheme": "http", ":path": "/seq.v1.Seq/Next", ":authority": "127.0.0.1", "content-type": "application/grpc", "te": "trailers"}
    block = b"".join(b"\0" + bytes([len(k)]) + k.encode() + bytes([len(v)]) + v.encode() for k, v in names.items())
    with socket.create_connection(("127.0.0.1", at)) as s:
        s.sendall(b"PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n" + frame(4, 0, 0, b"") + frame(1, 4, 1, block) + frame(0, 1, 1, bytes(5)))
        s.settimeout(5)
        got = b""
        while b"\x01\x05\0\0\0\x01" not in got:
            got += s.recv(4096)


def mail(at):
    tls = ssl._create_unverified_context()
    with smtplib.SMTP("127.0.0.1", at) as s:
        s.starttls(context=tls)
        try:
            s.login("bob@example.com", "wrong")
        except smtplib.SMTPException:
            pass


one = "version: 1\nroutes: [{ id: a, match: { path: /a }, "
proto = 'syntax = "proto3";\npackage seq.v1;\nservice Seq { rpc Next(Ask) returns (Ask); }\nmessage Ask { string id = 1; }\n'
modes = {
    "http": (http, one.replace("path:", "method: GET, path:") + "respond: { json: { ok: true } } }]\n"),
    "ws": (ws, one + "on_open: [{ json: { ok: true } }] }]\n"),
    "grpc": (grpc, "version: 1\nprotos: [seq.proto]\nroutes: [{ id: a, match: { service: seq.v1.Seq, method: Next }, respond: { message: { id: b } } }]\n"),
    "oidc": (oidc, 'version: 1\nclients: [{ id: web, redirect_uris: ["http://127.0.0.1/cb"], scopes: [openid] }]\nusers: [{ id: bob }]\n'),
    "mail": (mail, "version: 1\nusers: [{ name: bob, password_env: SEQ_PASSWORD, addresses: [bob@example.com] }]\n"),
    "ses": (ses, None),
    "mcp": (mcp, 'version: 1\nservers: [{ id: a, path: /mcp, info: { name: a, version: "1" }, on_message: [{ match: { method: ping }, then: [{ result: {} }] }] }]\n'),
}
with open(f"{folder}/seq.proto", "w") as f:
    f.write(proto)
for mode, (send, config) in modes.items():
    at, reads = port(), port()
    command = [sim, mode, "--addr", f"127.0.0.1:{at}"]
    if mode == "mail":
        command = [sim, mode, "--smtp", f"127.0.0.1:{at}", "--imap", "", "--imaps", "", "--control", f"127.0.0.1:{reads}", "--tls-name", "127.0.0.1", "--ca-out", f"{folder}/ca.pem"]
    else:
        reads = at
    if config:
        with open(f"{folder}/{mode}.yaml", "w") as f:
            f.write(config)
        command += ["--file", f"{folder}/{mode}.yaml"]
    with open(f"{folder}/{mode}.log", "w") as log:
        running = subprocess.Popen(command, stdout=log, stderr=log, env={"SEQ_PASSWORD": "invented-1"})
    try:
        for tries in range(100):
            try:
                socket.create_connection(("127.0.0.1", reads)).close()
                break
            except OSError:
                time.sleep(0.1)
        send(at)
        counts = []

        def count(**scope):
            return json.loads(ask(f"http://127.0.0.1:{reads}/__proctor/received?" + urllib.parse.urlencode(scope)))

        last = count()["last_seq"]
        for seq in (last, last + 1):
            counts.append(count(where=json.dumps({"$.seq": seq}))["count"])
        print(f"{mode}: {last} received, the last one read by its seq: {counts[0]}, the next one: {counts[1]}")
    except Exception as e:
        with open(f"{folder}/{mode}.log") as log:
            print(f"{mode}: {type(e).__name__}: {e}: {log.read()}")
    finally:
        running.kill()
        running.wait()
