import json, sys

from sims import ask, call, frames, logged

SECRET = "invented-key-1"
JSON, TEXT, FORM = "application/json", "text/plain", "application/x-www-form-urlencoded"
CARD = f'{{"card": {{"number": "{SECRET}"}}'
TWICE = f'{{"card": {{"number": "{SECRET}"}}, "card": {{}}}}'
LONG = f'{{"card": {{"number": "{SECRET}"}}, "note": "'
BODIES = {
    "broken": (CARD, JSON),
    "broken, as text": (" \n" + CARD, TEXT),
    "two values": (CARD + "}" + CARD + "}", JSON),
    "a key twice": (TWICE, JSON),
    "too deep": (CARD + ', "deep": ' + "[" * 10001 + "]" * 10001 + "}", JSON),
    "17 MiB": (LONG + "x" * (17 << 20) + '"}', JSON),
    "text, as JSON": (f"card {SECRET}", JSON),
    "text": (f"card {SECRET}", TEXT),
    "form": (f"card={SECRET}", FORM),
}
MESSAGE = f'{{"jsonrpc": "2.0", "method": "pay", "params": {{"card": {{"number": "{SECRET}"}}}}'
INITIALIZE = {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "shop", "version": SECRET}}}
SHOWN = ["text", "text_truncated", "json", "params", "client_info", "message_invalid", "refused", "body", "body_text", "body_truncated", "body_invalid", "body_sha256"]


def http(at):
    for body, kind in BODIES.values():
        ask(f"http://127.0.0.1:{at}/a", body.encode(), kind)


def ws(at):
    long = LONG + "x" * (64 << 10)
    frames(at, CARD, TWICE, long, f"card {SECRET}")


def mcp(at):
    twice = MESSAGE + ', "params": {"note": "' + "x" * (64 << 10) + '"}}'
    for body, kind in (MESSAGE, JSON), (f"[{MESSAGE}}}]", JSON), (twice, JSON), (MESSAGE + "x" * (17 << 20), JSON), (f"card {SECRET}", TEXT), (json.dumps(INITIALIZE), JSON):
        ask(f"http://127.0.0.1:{at}/mcp", body.encode(), kind)


def grpc(at):
    call(at, "/pay.v1.Payments/Charge", b"\x0a\x08\x08\xff\xff\xff\xff\xff\xff\x7f")


proto = """syntax = "proto3";
package pay.v1;
import "google/protobuf/timestamp.proto";
service Payments { rpc Charge(Order) returns (Order); }
message Order { google.protobuf.Timestamp born = 1; }
"""
modes = {
    "http": (http, "version: 1\nredact: { json_paths: [card.number] }\nroutes: [{ id: a, match: { method: POST, path: /a }, record: { sha256: [$] }, respond: { json: {} } }]\n"),
    "ws": (ws, "version: 1\nredact: { json_paths: [card.number] }\nroutes: [{ id: a, match: { path: /a } }]\n"),
    "mcp": (mcp, 'version: 1\nredact: { json_paths: [params.card.number, params.clientInfo.version] }\nservers: [{ id: a, path: /mcp, info: { name: a, version: "1" } }]\n'),
    "grpc": (grpc, "version: 1\nprotos: [pay.proto]\nredact: { fields: [born] }\nroutes: [{ id: a, match: { service: pay.v1.Payments, method: Charge }, respond: { message: {} } }]\n"),
}
for mode, entries, printed in logged(sys.argv[1], proto, modes):
    names = iter(BODIES)
    for entry in entries:
        for kept in entry.get("messages", [entry]):
            shown = {k: v[:100] if isinstance(v, str) else v for k, v in kept.items() if v and k in SHOWN}
            print(f"{mode}{': ' + next(names) if mode == 'http' else ''}: {json.dumps(shown, sort_keys=True)}")
    print(f"{mode}: the printed messages hold the secret {printed.count(SECRET)} times")
