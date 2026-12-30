import base64, contextlib, json, shutil, socket, subprocess, tempfile, time, urllib.error, urllib.parse, urllib.request


def port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def ask(url, body=None, kind="application/json"):
    try:
        with urllib.request.urlopen(urllib.request.Request(url, body, {"Content-Type": kind, "Accept": "application/json, text/event-stream"} if body else {})) as answer:
            return answer.read()
    except urllib.error.HTTPError:
        return b""


def upgrade(s, at):
    s.sendall(f"GET /a HTTP/1.1\r\nHost: 127.0.0.1:{at}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: {base64.b64encode(bytes(16)).decode()}\r\nSec-WebSocket-Version: 13\r\n\r\n".encode())
    s.recv(4096)


def frames(at, *texts):
    with socket.create_connection(("127.0.0.1", at)) as s:
        upgrade(s, at)
        for text in texts:
            size = len(text)
            length = bytes([0x80 | size]) if size < 126 else b"\xfe" + size.to_bytes(2, "big") if size < 1 << 16 else b"\xff" + size.to_bytes(8, "big")
            s.sendall(b"\x81" + length + bytes(4) + text.encode())
        s.sendall(b"\x88\x80" + bytes(4))
        while s.recv(4096):
            pass


def call(at, method, message):
    def frame(kind, flags, stream, payload):
        return len(payload).to_bytes(3, "big") + bytes([kind, flags]) + stream.to_bytes(4, "big") + payload

    names = {":method": "POST", ":scheme": "http", ":path": method, ":authority": "127.0.0.1", "content-type": "application/grpc", "te": "trailers"}
    block = b"".join(b"\0" + bytes([len(k)]) + k.encode() + bytes([len(v)]) + v.encode() for k, v in names.items())
    with socket.create_connection(("127.0.0.1", at)) as s:
        s.sendall(b"PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n" + frame(4, 0, 0, b"") + frame(1, 4, 1, block) + frame(0, 1, 1, b"\0" + len(message).to_bytes(4, "big") + message))
        s.settimeout(5)
        got = b""
        while b"\x01\x05\0\0\0\x01" not in got:
            more = s.recv(4096)
            if not more:
                raise ConnectionError(f"the server ended the connection after {got!r}, before its trailers")
            got += more


@contextlib.contextmanager
def running(command, folder, mode, reads):
    with open(f"{folder}/{mode}.log", "w") as log:
        program = subprocess.Popen(command, stdout=log, stderr=log, env={"SEQ_PASSWORD": "invented-1"})
    try:
        for tries in range(100):
            try:
                socket.create_connection(("127.0.0.1", reads)).close()
                break
            except OSError:
                time.sleep(0.1)
        yield program
    except Exception as e:
        with open(f"{folder}/{mode}.log") as log:
            print(f"{mode}: {type(e).__name__}: {e}: {log.read()}")
    finally:
        program.kill()
        program.wait()


def received(at, **scope):
    return json.loads(ask(f"http://127.0.0.1:{at}/__proctor/received?" + urllib.parse.urlencode(scope)))


def logged(tmp, proto, modes):
    folder = tempfile.mkdtemp(dir=tmp)
    with open(f"{folder}/pay.proto", "w") as f:
        f.write(proto)
    for mode, (send, config) in modes.items():
        with open(f"{folder}/{mode}.yaml", "w") as f:
            f.write(config)
        at = port()
        with running([shutil.which("proctor-sim"), mode, "--addr", f"127.0.0.1:{at}", "--file", f"{folder}/{mode}.yaml"], folder, mode, at):
            send(at)
            with open(f"{folder}/{mode}.log") as log:
                yield mode, received(at)["entries"], log.read()
