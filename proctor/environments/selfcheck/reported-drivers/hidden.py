import json, shutil, sys, tempfile

from sims import ask, call, port, received, running

SECRET = "invented-key-1"
FORM = "application/x-www-form-urlencoded"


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
            kept = entry.get("message") or entry["form"] or entry["body_text"][:80]
            print(f"{mode}: {json.dumps(kept, sort_keys=True)}")
