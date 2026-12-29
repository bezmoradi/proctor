import struct
import urllib.parse

from talk import Driver, closed_port, message, serve, serve_http, show

SECRET = "invented-key-1"


def kafka(connection, asked):
    while size := asked.read(4):
        body = asked.read(struct.unpack(">i", size)[0])
        key, version, number = struct.unpack(">hhi", body[:8])
        if key == 18:
            keys = [(3, 0, 4), (17, 1, 1), (18, 0, 0), (36, 0, 0)]
            answer = struct.pack(">hi", 0 if version == 0 else 35, len(keys)) + b"".join(struct.pack(">hhh", *k) for k in keys)
        elif key == 17:
            answer = struct.pack(">hih", 0, 1, 5) + b"PLAIN"
        else:
            said = f"nobody signs in with {SECRET}".encode()
            answer = struct.pack(">hh", 58, len(said)) + said + struct.pack(">i", 0)
        connection.sendall(struct.pack(">ii", len(answer) + 4, number) + answer)


driver = Driver("kafka", {"read_topics": ["orders"]}, {"bootstrap_servers": [f"127.0.0.1:{serve(kafka)}"], "sasl_mechanism": "PLAIN", "username": "shop"}, {"password": SECRET})
show("kafka", driver.ready())
driver.end()

broker, watcher = "invented/key 1", "invented/key 2"
urls = {"url": f"amqp://shop:{urllib.parse.quote(broker, safe='')}@127.0.0.1:{closed_port()}/%2F"}
reasons = []


def manage(request, asked):
    status, reason = reasons.pop(0)
    return status, {"Content-Type": "application/json"}, ('{"reason": "' + reason + '"}').encode()


urls["management_url"] = f"http://watch:{urllib.parse.quote(watcher, safe='')}@127.0.0.1:{serve_http(manage)}"
driver = Driver("rabbitmq", {"observe_queues": ["jobs"]}, {}, urls)
forms = [*urls.values()]
for password in (broker, watcher):
    forms += [password, urllib.parse.quote(password, safe=""), urllib.parse.quote_plus(password, safe="")]
told = [(500, "a note on " + form) for form in forms]
told += [(401, watcher), (500, "a" * 190 + " " + broker)]
for status, reason in told:
    reasons.append((status, reason))
    show("rabbitmq", message(driver.call("queue", {"queue": "jobs"})).replace("a" * 190, "190 a and"))
driver.end()
