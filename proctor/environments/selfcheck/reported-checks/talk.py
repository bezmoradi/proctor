import base64
import json
import os
import socket
import struct
import sys

port = int(sys.argv[1])


def text(part):
    kind, _, rest = part.partition(":")
    if kind == "plain":
        word, size = rest.split(":")
        return word.ljust(int(size), ".")
    if kind == "many":
        word, count = rest.split(":")
        return [word] * int(count)
    name, k, size = rest.split(":")
    message = {"id": name, "k": k, "pad": "." * int(size)}
    if kind == "hidden":
        message["key"] = "sim-value"
    return json.dumps(message)


def frame(op, data):
    mask = os.urandom(4)
    size = len(data)
    if size < 126:
        head = bytes([0x80 | op, 0x80 | size])
    elif size < 65536:
        head = bytes([0x80 | op, 0x80 | 126]) + struct.pack(">H", size)
    else:
        head = bytes([0x80 | op, 0x80 | 127]) + struct.pack(">Q", size)
    return head + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(data))


messages = []
for part in sys.argv[2:]:
    made = text(part)
    messages += made if isinstance(made, list) else [made]
with socket.create_connection(("127.0.0.1", port), timeout=20) as conn:
    key = base64.b64encode(os.urandom(16)).decode()
    conn.sendall((f"GET /chat HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"
                  f"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {key}\r\n\r\n").encode())
    answer = b""
    while b"\r\n\r\n" not in answer:
        answer += conn.recv(4096)
    if b" 101 " not in answer.split(b"\r\n")[0]:
        sys.exit(answer.decode())
    conn.sendall(b"".join(frame(1, m.encode()) for m in messages) + frame(8, struct.pack(">H", 1000)))
    while conn.recv(4096):
        pass
print("sent", len(messages))
