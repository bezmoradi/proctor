import struct

from talk import Driver, serve, serve_http, show

SECRET = "invented-key-1"


def redis(connection, asked):
    while count := asked.readline()[1:]:
        for _ in range(int(count)):
            asked.read(int(asked.readline()[1:]) + 2)
        connection.sendall(f"-WRONGPASS nobody signs in with {SECRET}\r\n".encode())


def postgres(connection, asked):
    asked.read(struct.unpack(">I", asked.read(4))[0] - 4)
    said = f"no entry for {SECRET}, password=another-1 or postgres://shop:another-2@db/shop"
    fields = b"SFATAL\0C28P01\0M" + said.encode() + b"\0\0"
    connection.sendall(b"E" + struct.pack(">I", len(fields) + 4) + fields)
    asked.read()


def mysql(connection, asked):
    said = f"no entry for {SECRET}, password=another-1 or shop:another-2@tcp(db:3306)/shop"
    packet = b"\xff" + struct.pack("<H", 1040) + b"#08004" + said.encode()
    connection.sendall(struct.pack("<I", len(packet)) + packet)
    asked.read()


def bson(fields):
    body = b""
    for name, value in fields.items():
        key = name.encode() + b"\0"
        if isinstance(value, bool):
            body += b"\x08" + key + bytes([value])
        elif isinstance(value, float):
            body += b"\x01" + key + struct.pack("<d", value)
        elif isinstance(value, int):
            body += b"\x10" + key + struct.pack("<i", value)
        else:
            body += b"\x02" + key + struct.pack("<i", len(value) + 1) + value.encode() + b"\0"
    return struct.pack("<i", len(body) + 5) + body + b"\0"


def mongodb(connection, asked):
    while head := asked.read(16):
        size, number, _, kind = struct.unpack("<iiii", head)
        body = asked.read(size - 16)
        if body[10:].startswith(b"saslStart\0"):
            reply = {"ok": 0.0, "code": 18, "codeName": "AuthenticationFailed", "errmsg": f"no entry for {SECRET} or mongodb://shop:another-2@db"}
        else:
            reply = {"ok": 1.0, "helloOk": True, "isWritablePrimary": True, "ismaster": True, "maxBsonObjectSize": 1 << 24, "maxMessageSizeBytes": 48000000, "maxWriteBatchSize": 100000, "minWireVersion": 0, "maxWireVersion": 21, "readOnly": False}
        if kind == 2004:
            answer = struct.pack("<iqii", 8, 0, 0, 1) + bson(reply)
            kind = 1
        else:
            answer = struct.pack("<I", 0) + b"\0" + bson(reply)
            kind = 2013
        connection.sendall(struct.pack("<iiii", len(answer) + 16, 1, number, kind) + answer)


def cassandra(connection, asked):
    while head := asked.read(9):
        version, _, stream, kind, size = struct.unpack(">BBhBI", head)
        asked.read(size)
        if version > 4:
            said = b"Invalid or unsupported protocol version (5); supported versions are (3/v3, 4/v4)"
            version, kind, body = 4, 0, struct.pack(">iH", 0x000A, len(said)) + said
        elif kind == 5:
            kind, body = 6, struct.pack(">H", 0)
        elif kind == 1:
            name = b"org.apache.cassandra.auth.PasswordAuthenticator"
            kind, body = 3, struct.pack(">H", len(name)) + name
        else:
            said = f"nobody signs in with {SECRET}".encode()
            kind, body = 0, struct.pack(">iH", 0x0100, len(said)) + said
        connection.sendall(struct.pack(">BBhBI", version | 0x80, 0, stream, kind, len(body)) + body)


def aws(request, asked):
    return 400, {"Content-Type": "application/x-amz-json-1.0"}, f'{{"__type":"com.amazonaws#ValidationException","message":"no entry for {SECRET} of invented-id-1"}}'.encode()


def ready(name, policy, connection, secrets):
    driver = Driver(name, policy, connection, secrets)
    show(name, driver.configured if "error" in driver.configured else driver.ready())
    driver.end()


ready("redis", {"keys": ["a"]}, {"address": f"127.0.0.1:{serve(redis)}"}, {"password": SECRET})
shop = {"connections": {"shop": {"objects": ["orders"]}}}
ready("postgres", shop, {}, {"shop_dsn": f"postgres://shop:{SECRET}@127.0.0.1:{serve(postgres)}/shop?sslmode=disable"})
ready("mysql", shop, {}, {"shop_dsn": f"shop:{SECRET}@tcp(127.0.0.1:{serve(mysql)})/shop"})
ready("mongodb", {"connections": {"shop": {"database": "shop", "collections": ["orders"]}}}, {}, {"shop_uri": f"mongodb://shop:{SECRET}@127.0.0.1:{serve(mongodb)}/?directConnection=true"})
ready("cassandra", {"connections": {"shop": {"keyspace": "shop", "tables": ["orders"], "consistency": "one"}}}, {"hosts": [f"127.0.0.1:{serve(cassandra)}"], "username": "shop"}, {"password": SECRET})
port = serve_http(aws)
keys = {"access_key": "invented-id-1", "secret_key": SECRET}
place = {"endpoint": f"http://127.0.0.1:{port}", "region": "us-east-1"}
ready("dynamodb", {"tables": {"orders": "shop-orders"}}, place, keys)
ready("sqs", {"queues": {"jobs": "shop-jobs"}}, place, keys)
