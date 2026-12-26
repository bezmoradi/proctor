import json
import os
import re

from mailsim import Mailbox, start_mail
from simulators import FOLDER, ask, start, stop, write

WRAPS_TO_FIVE_SECONDS = 2**58 + 5000


def mail():
    port = start_mail()
    imaps = port("imaps")

    def told(line):
        try:
            print(f"{line}: {Mailbox(imaps).login().send(line)}")
        except OSError as error:
            print(f"{line}: {type(error).__name__}")

    told("FETCH 1 BODY[]<1.9223372036854775807>")
    told("NOOP")
    for part in ["6.13", "6.4294967295", "99999.1", "4294967295.4294967295", "6.0", "6.013", "6.4294967296", "4294967296.1", "6"]:
        told(f"FETCH 1 BODY[HEADER.FIELDS (SUBJECT)]<{part}>")
    told("FETCH 1 BODY[4294967296]")
    told("FETCH 1 BODY[1.99999999999999999999.MIME]")
    told("FETCH * UID")
    told("FETCH 4294967295 UID")
    told("UID FETCH 4294967295 UID")
    told("UID SEARCH UID 4294967295")
    told("FETCH 4294967296 UID")
    told("SEARCH LARGER 4294967295")
    told("SEARCH LARGER 4294967296")
    told("SEARCH SMALLER -0")
    told("NOOP {4294967295}")
    told("NOOP {4294967296}")
    told("NOOP {99999999999999999999}")
    told("NOOP {99999999999999999999+}")
    with open(os.path.join(FOLDER, "mail.log")) as log:
        print("logged:", re.search(r"answered BYE .*", log.read())[0])
    seeded = {"user": "a@example.test", "messages": [{"from": "c@example.test", "text": "x"}], "ttl_ms": WRAPS_TO_FIVE_SECONDS}
    fault = {"protocol": "imap", "command": "NOOP", "answer": "NO", "text": "later", "ttl_ms": WRAPS_TO_FIVE_SECONDS}
    print("mail seed:", ask(port("http"), "POST", "/__proctor/seeds", json.dumps(seeded)))
    print("mail fault:", ask(port("http"), "POST", "/__proctor/faults", json.dumps(fault)))


def http():
    faults = {
        "ttl_ms": {"status": 500, "ttl_ms": WRAPS_TO_FIVE_SECONDS},
        "delay_ms": {"delay_ms": WRAPS_TO_FIVE_SECONDS},
        "answers' ttl_ms": {"answers": [{"status": 200}], "ttl_ms": WRAPS_TO_FIVE_SECONDS},
        "an answer's delay_ms": {"answers": [{"status": 200, "delay_ms": WRAPS_TO_FIVE_SECONDS}]},
    }
    routes = "version: 1\nroutes:\n" + "".join(f"  - {{ id: r{i}, match: {{ method: GET, path: /{i} }}, respond: {{ status: 200 }} }}\n" for i in range(len(faults)))
    port = start("http", "--addr", "127.0.0.1:0", "--file", write("http.yaml", routes))("http")
    for i, (what, fault) in enumerate(faults.items()):
        print(f"http {what}:", ask(port, "POST", "/__proctor/faults", json.dumps({"route": f"r{i}", **fault})))


def grpc():
    write("notes.proto", 'syntax = "proto3";\npackage notes;\nmessage Note { string text = 1; }\nservice Notes { rpc Get(Note) returns (Note); rpc Put(Note) returns (Note); }\n')
    routes = "version: 1\nprotos: [notes.proto]\nroutes:\n  - { id: r, match: { service: notes.Notes, method: Get }, respond: { message: { text: a } } }\n"
    port = start("grpc", "--addr", "127.0.0.1:0", "--file", write("grpc.yaml", routes))("on")
    print("grpc ttl_ms:", ask(port, "POST", "/__proctor/faults", json.dumps({"method": "notes.Notes/Get", "code": "INTERNAL", "ttl_ms": WRAPS_TO_FIVE_SECONDS})))
    print("grpc delay_ms:", ask(port, "POST", "/__proctor/faults", json.dumps({"method": "notes.Notes/Put", "delay_ms": WRAPS_TO_FIVE_SECONDS})))


def oidc():
    client = '{ id: %s, redirect_uris: ["http://127.0.0.1/cb"], scopes: [openid] }'
    clients = f"version: 1\nclients: [{client % 'one'}, {client % 'two'}]\n" + 'users: [{ id: bob, claims: { email: bob@example.test } }]\n'
    port = start("oidc", "--addr", "127.0.0.1:0", "--file", write("oidc.yaml", clients))("http")
    print("oidc ttl_ms:", ask(port, "POST", "/__proctor/logins", json.dumps({"client": "one", "ttl_ms": WRAPS_TO_FIVE_SECONDS})))
    print("oidc lifetimes_ms:", ask(port, "POST", "/__proctor/logins", json.dumps({"client": "two", "lifetimes_ms": {"code": WRAPS_TO_FIVE_SECONDS}})))


def otel():
    port = start("otel", "--addr", "127.0.0.1:0")("http")
    span = {"traceId": "0" * 31 + "1", "spanId": "0" * 15 + "1", "name": "late", "startTimeUnixNano": "1", "endTimeUnixNano": str(2**64 - 1)}
    ask(port, "POST", "/v1/traces", json.dumps({"resourceSpans": [{"scopeSpans": [{"spans": [span]}]}]}))
    print("otel end_time:", re.search(r'"end_time":"([^"]*)"', ask(port, "POST", "/__proctor/spans", "{}"))[1])


try:
    for simulator in [mail, http, grpc, oidc, otel]:
        simulator()
finally:
    stop()
