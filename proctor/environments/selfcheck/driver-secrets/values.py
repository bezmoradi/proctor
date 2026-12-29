import base64
import hashlib
import json
import sys
import time

from talk import Driver, message, serve, serve_http

TEXTS = {
    "an object": '{"a": [{"b": 1}, {"b": 2}], "c": {"b": 1.50}} ',
    "a key twice": '{"a": {"b": 1, "b": 2}}',
    "a key twice after a list": '{"a": [1], "a": 2}',
    "two values": "{} {}",
    "a stray end": '{"a": 1}}',
    "nothing": "",
    "a number": "42",
    "words": "forty-two",
}
TYPES = ["text/plain", "application/problem+json; charset=utf-8"]


def told(value, reason=None):
    return f"{json.dumps(value)}" if reason is None else f"{json.dumps(value)} ({reason})"


def answer(request, asked):
    _, text, kind = request.path.split("/")
    return 200, {"Content-Type": TYPES[int(kind)]}, list(TEXTS.values())[int(text)].encode()


http = Driver("http", None, {"base_url": f"http://127.0.0.1:{serve_http(answer)}", "user_agent": "proctor-selfcheck/0"}, {})
for i, name in enumerate(TEXTS):
    for j, kind in enumerate(TYPES):
        fact = http.call("request", {"method": "GET", "path": f"/{i}/{j}"})["result"]["fact"]
        print(f"http, {name} as {kind}: {'body ' + told(fact['body']) if 'body' in fact else 'text ' + told(fact.get('body_text'), fact.get('body_invalid', 'no reason'))}")
http.end()


def frames(connection, asked):
    key = ""
    while (line := asked.readline().strip()) != b"":
        name, _, value = line.decode().partition(": ")
        key = value if name.lower() == "sec-websocket-key" else key
    accept = base64.b64encode(hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest()).decode()
    connection.sendall(f"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: {accept}\r\n\r\n".encode())
    for text in TEXTS.values():
        connection.sendall(b"\x81" + bytes([len(text)]) + text.encode())
    asked.read()


ws = Driver("ws", {}, {"base_url": f"ws://127.0.0.1:{serve(frames)}"}, {})
opened = ws.call("connect", {"path": "/live"})
handle = opened["result"]["handle"] if "result" in opened else message(opened)
fact = {"count": 0}
until = time.monotonic() + 10
while fact["count"] < len(TEXTS):
    if time.monotonic() > until:
        sys.exit(f"ws: {fact['count']} of {len(TEXTS)} messages after 10 seconds")
    fact = ws.call("messages", {}, handle=handle)["result"]["fact"]
    time.sleep(0.05)
for name, kept in zip(TEXTS, fact["messages"]):
    print(f"ws, {name}: {told(kept.get('json', 'no JSON'))}")
ws.end()


def queue(request, asked):
    if request.headers["X-Amz-Target"].endswith("GetQueueUrl"):
        return 200, {}, json.dumps({"QueueUrl": f"http://{request.headers['Host']}/1/shop-jobs"}).encode()
    if request.headers["X-Amz-Target"].endswith("GetQueueAttributes"):
        return 200, {}, json.dumps({"Attributes": dict.fromkeys(["ApproximateNumberOfMessages", "ApproximateNumberOfMessagesNotVisible", "ApproximateNumberOfMessagesDelayed"], "0")}).encode()
    return 200, {}, json.dumps({"Messages": [{"MessageId": name, "ReceiptHandle": name, "Body": text, "MD5OfBody": hashlib.md5(text.encode()).hexdigest()} for name, text in TEXTS.items()]}).encode()


sqs = Driver("sqs", {"queues": {"jobs": "shop-jobs"}}, {"endpoint": f"http://127.0.0.1:{serve_http(queue)}", "region": "us-east-1"}, {"access_key": "invented-id-1", "secret_key": "invented-key-1"})
peeked = sqs.call("peek", {"queue": "jobs"})
for kept in peeked["result"]["fact"]["messages"] if "result" in peeked else [{"message_id": message(peeked)}]:
    print(f"sqs, {kept['message_id']}: {told(kept.get('body', 'no JSON'))}")
sqs.end()
