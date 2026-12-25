import base64
import os
import socket
import struct
import sys

port, count, last = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
first = sys.argv[4] if len(sys.argv) > 4 else "ready"


def frame(op, data):
    mask = os.urandom(4)
    head = bytes([0x80 | op])
    head += bytes([0x80 | len(data)]) if len(data) < 126 else bytes([0x80 | 126]) + struct.pack(">H", len(data))
    return head + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(data))


with socket.create_connection(("127.0.0.1", port), timeout=20) as conn:
    key = base64.b64encode(os.urandom(16)).decode()
    conn.sendall((f"GET /chat HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"
                  f"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {key}\r\n\r\n").encode())
    answer = b""
    while b"\r\n\r\n" not in answer:
        answer += conn.recv(4096)
    if b" 101 " not in answer.split(b"\r\n")[0]:
        sys.exit(answer.decode())
    conn.sendall(frame(1, first.encode()) + b"".join(frame(1, b"ready") for _ in range(count - 2)) + frame(1, last.encode()) + frame(8, struct.pack(">H", 1000)))
    while conn.recv(4096):
        pass
print("sent", count)
