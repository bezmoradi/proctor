import base64, json, smtplib, socket, ssl, sys, tempfile

from sims import ask, call, port, received, running

sim, folder = sys.argv[1], tempfile.mkdtemp(dir=sys.argv[2])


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
    call(at, "/seq.v1.Seq/Next", b"")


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
    with running(command, folder, mode, reads):
        send(at)
        last = received(reads)["last_seq"]
        counts = [received(reads, where=json.dumps({"$.seq": seq}))["count"] for seq in (last, last + 1)]
        print(f"{mode}: {last} received, the last one read by its seq: {counts[0]}, the next one: {counts[1]}")
