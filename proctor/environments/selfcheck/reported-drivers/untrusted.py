import contextlib
import pathlib
import re
import shutil
import socket
import subprocess
import sys
import threading

from sims import port, running
from talk import Driver, closed_port, message, serve

tmp = pathlib.Path(sys.argv[1])
ROUTES = "version: 1\nroutes:\n  - { id: a, match: { method: POST, path: /a }, respond: { json: { ok: a } } }\n"
PROTO = 'syntax = "proto3";\npackage shop.v1;\nmessage Order { string id = 1; }\nservice Orders { rpc Get(Order) returns (Order); }\n'
GRPC_ROUTES = "version: 1\nprotos: [orders.proto]\nroutes:\n  - { id: a, match: { service: shop.v1.Orders, method: Get }, respond: { message: { id: a } } }\n"
ASKS_FOR_TLS = 8
MYSQL_GREETING = b"\x0a8.4.0\x00\x01\x00\x00\x0012345678\x00\xff\xff\xff\x02\x00\xff\xdf\x15" + bytes(10) + b"123456789012\x00caching_sha2_password\x00"
DRIVERS = ("cassandra", "dynamodb", "fake", "grpc", "http", "kafka", "mcp", "mongodb", "mysql", "otel", "postgres", "rabbitmq", "redis", "sqs", "ws")


def through(opening, target):
    def talk(client, sent):
        opening(client)
        with socket.create_connection(("127.0.0.1", target)) as server:

            def back():
                with contextlib.suppress(OSError):
                    while got := server.recv(65536):
                        client.sendall(got)
                    client.shutdown(socket.SHUT_WR)

            threading.Thread(target=back, daemon=True).start()
            while got := client.recv(65536):
                server.sendall(got)

    return serve(talk)


def postgres_opening(client):
    client.recv(ASKS_FOR_TLS, socket.MSG_WAITALL)
    client.sendall(b"S")


def mysql_opening(client):
    client.sendall(len(MYSQL_GREETING).to_bytes(3, "little") + b"\x00" + MYSQL_GREETING)
    size = int.from_bytes(client.recv(4, socket.MSG_WAITALL)[:3], "little")
    client.recv(size, socket.MSG_WAITALL)


def connection(name, at, ca):
    host = f"127.0.0.1:{at}"
    given = {"ca_bundle": ca} if ca else {}
    own = {"app_ca_bundle": ca} if ca else {}
    table = {"app": {"objects": ["orders"]}}
    keys = {"access_key": "invented-id", "secret_key": "invented-key"}
    return {
        "cassandra": ({"connections": {"app": {"keyspace": "shop", "tables": ["orders"]}}}, {"hosts": [host], "datacenter": "dc1", "username": "shop", "tls": True, **given}, {"password": "invented"}),
        "dynamodb": ({"tables": {"orders": "shop-orders"}}, {"endpoint": f"https://{host}", "region": "us-east-1", **given}, keys),
        "fake": ({"mode": "http"}, {"endpoint": f"https://{host}", **given}, {}),
        "grpc": ({"protos": ["orders.proto"], "proto_files": {"orders.proto": PROTO}, "methods": {"shop.v1.Orders/Get": {"kind": "observe"}}, "health": {"service": ""}}, {"target": host, "user_agent": "selfcheck/0", **given}, {}),
        "http": (None, {"base_url": f"https://{host}", "ready_path": "/ready", "user_agent": "selfcheck/0", **given}, {}),
        "kafka": ({"read_topics": ["orders"]}, {"bootstrap_servers": [host], "tls": True, **given}, {}),
        "mcp": ({}, {"base_url": f"https://{host}", "user_agent": "selfcheck/0", **given}, {}),
        "mongodb": ({"connections": {"app": {"database": "shop", "collections": ["orders"]}}}, given, {"app_uri": f"mongodb://shop:invented@{host}/shop?tls=true"}),
        "mysql": ({"connections": table}, own, {"app_dsn": f"shop:invented@tcp({host})/shop?tls=true"}),
        "otel": (None, {"endpoint": f"https://{host}"}, {}),
        "postgres": ({"connections": table}, {}, {"app_dsn": f"postgres://shop:invented@{host}/shop?sslmode=verify-full" + (f"&sslrootcert={ca}" if ca else "")}),
        "rabbitmq": ({"observe_queues": ["jobs"]}, given, {"url": f"amqps://shop:invented@{host}/shop"}),
        "redis": ({"keys": ["orders:*"]}, {"address": host, "tls": True, **given}, {}),
        "sqs": ({"queues": {"jobs": "shop-jobs"}}, {"endpoint": f"https://{host}", "region": "us-east-1", **given}, keys),
        "ws": ({}, {"base_url": f"wss://{host}", "ready_path": "/ready", **given}, {}),
    }[name]


def told(label, name, at, ca, said):
    driver = Driver(name, *connection(name, at, ca))
    if "error" in driver.configured:
        said[label, name] = f"not configured: {message(driver.configured)}"
        return
    answer = driver.ready()
    lasting = answer["result"]["lasting"] if "result" in answer else answer["error"]["data"]["lasting"]
    driver.end()
    text = re.sub(r"127\.0\.0\.1:\d+(->127\.0\.0\.1:\d+)?", "HOST", message(answer))
    said[label, name] = ("isn't retried" if lasting else "is retried") + ": " + re.sub(r"x509: .*?(?=\"?; |\"?$)", "x509: WHY", text)


def sim(mode, name, at):
    command = [shutil.which("proctor-sim"), mode, "--file", str(tmp / f"{mode}.yaml"), "--addr", f"127.0.0.1:{at}"]
    made = ["--tls-name", name, "--ca-out", authority(mode, name)]
    if name in OWN:
        made = ["--cert", authority(mode, name), "--key", certificate(authority(mode, name), OWN[name])]
    return running([*command, *made], tmp, f"{mode}-{name}", at)


def certificate(path, extensions):
    asked = ["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=127.0.0.1", "-keyout", path + ".key", "-out", path]
    for extension in extensions:
        asked += ["-addext", extension]
    subprocess.run(asked, check=True, capture_output=True)
    return path + ".key"


def authority(mode, name):
    return str(tmp / f"{mode}-{name}.pem")


def address(driver, name):
    target = ports["grpc" if driver == "grpc" else "http", name]
    return through(OPENINGS[driver], target) if driver in OPENINGS else target


said = {}
OWN = {"client": ["subjectAltName=IP:127.0.0.1", "extendedKeyUsage=clientAuth"], "common-name": []}
OPENINGS = {"postgres": postgres_opening, "mysql": mysql_opening}
(tmp / "http.yaml").write_text(ROUTES)
(tmp / "orders.proto").write_text(PROTO)
(tmp / "grpc.yaml").write_text(GRPC_ROUTES)
ports = {(mode, name): port() for mode in ("http", "grpc") for name in ("127.0.0.1", "shop.test", *OWN)}
with contextlib.ExitStack() as sims:
    for (mode, name), at in ports.items():
        sims.enter_context(sim(mode, name, at))
    cases = [("an unknown authority", name, address(name, "127.0.0.1"), None) for name in DRIVERS]
    cases += [("another name", name, address(name, "shop.test"), authority("grpc" if name == "grpc" else "http", "shop.test")) for name in DRIVERS if name != "otel"]
    for label, kind in (("a client's certificate", "client"), ("a common name only", "common-name")):
        cases += [(label, name, address(name, kind), authority("grpc" if name == "grpc" else "http", kind)) for name in ("cassandra", "grpc", "http")]
    member, absent = address("mongodb", "127.0.0.1"), closed_port()
    cases += [("one of two servers up", "mongodb", f"{absent},127.0.0.1:{member}", None), ("the other of two up", "mongodb", f"{member},127.0.0.1:{absent}", None)]
    cases += [("no server yet", name, closed_port(), None) for name in DRIVERS]
    threads = [threading.Thread(target=told, args=(*case, said)) for case in cases]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()
for (label, name), text in sorted(said.items()):
    print(f"{name}, {label}, {text}")
