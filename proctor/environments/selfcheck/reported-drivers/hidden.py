import json, shutil, socket, sys, tempfile

from sims import ask, call, port, received, running, upgrade

SECRET = "invented-key-1"
FORM = "application/x-www-form-urlencoded"
CARD = {"brand": "visa", "number": SECRET}
ORDER = json.dumps({"params": {"card": CARD, "others": [CARD, CARD]}}).encode()
PATHS = "[params.card.number, params.others.number]"


def http(at):
    ask(f"http://127.0.0.1:{at}/a", ORDER)
    ask(f"http://127.0.0.1:{at}/a", f"name=ada&pin={SECRET}&p%69n={SECRET}".encode(), FORM)


def ws(at):
    with socket.create_connection(("127.0.0.1", at)) as s:
        upgrade(s, at)
        s.sendall(b"\x81\xfe" + len(ORDER).to_bytes(2, "big") + bytes(4) + ORDER + b"\x88\x80" + bytes(4))
        while s.recv(4096):
            pass


def mcp(at):
    ask(f"http://127.0.0.1:{at}/mcp", ORDER.replace(b"{", b'{"jsonrpc": "2.0", "id": 1, "method": "pay", ', 1))


def field(number, value):
    return bytes([number << 3 | 2, len(value)]) + value


def grpc(at):
    card = field(1, b"visa") + field(2, SECRET.encode())
    call(at, "/pay.v1.Payments/Charge", field(1, card) + field(2, card) + field(2, card) + field(3, SECRET.encode()) + field(4, b"ada"))


def oidc(at):
    secret = f"grant_type=none&client_secret={SECRET}"
    for body, kind in (secret, FORM), (secret + "&note=%zz", FORM), (secret, "text/plain"), (secret + "&note=" + "x" * (1 << 20), FORM):
        ask(f"http://127.0.0.1:{at}/token", body.encode(), kind)


proto = """syntax = "proto3";
package pay.v1;
service Payments { rpc Charge(Order) returns (Order); }
message Card { string brand = 1; string number = 2; }
message Order { Card card = 1; repeated Card others = 2; string pin = 3; string name = 4; }
"""
modes = {
    "http": (http, f"version: 1\nredact: {{ json_paths: {PATHS}, form: [pin] }}\nroutes: [{{ id: a, match: {{ method: POST, path: /a }}, respond: {{ json: {{}} }} }}]\n"),
    "ws": (ws, f"version: 1\nredact: {{ json_paths: {PATHS} }}\nroutes: [{{ id: a, match: {{ path: /a }} }}]\n"),
    "mcp": (mcp, f'version: 1\nredact: {{ json_paths: {PATHS} }}\nservers: [{{ id: a, path: /mcp, info: {{ name: a, version: "1" }}, on_message: [{{ match: {{ method: pay }}, then: [{{ result: {{}} }}] }}] }}]\n'),
    "grpc": (grpc, "version: 1\nprotos: [pay.proto]\nredact: { fields: [card.number, others.number, pin] }\nroutes: [{ id: a, match: { service: pay.v1.Payments, method: Charge }, respond: { message: {} } }]\n"),
    "oidc": (oidc, 'version: 1\nclients: [{ id: web, redirect_uris: ["http://127.0.0.1/cb"], scopes: [openid] }]\nusers: [{ id: bob }]\n'),
}
folder = tempfile.mkdtemp(dir=sys.argv[1])
with open(f"{folder}/pay.proto", "w") as f:
    f.write(proto)
for mode, (send, config) in modes.items():
    with open(f"{folder}/{mode}.yaml", "w") as f:
        f.write(config)
    at = port()
    with running([shutil.which("proctor-sim"), mode, "--addr", f"127.0.0.1:{at}", "--file", f"{folder}/{mode}.yaml"], folder, mode, at):
        send(at)
        for entry in received(at)["entries"]:
            kept = entry.get("messages") or entry.get("params") or entry.get("message") or entry.get("form") or entry.get("body") or entry["body_text"][:80]
            print(f"{mode}: {json.dumps(kept, sort_keys=True)}")
