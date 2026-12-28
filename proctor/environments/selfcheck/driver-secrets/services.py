import json

from talk import Driver, closed_port, serve_http, show

SECRET = "invented/key 1"
ALICE = {"identity": "alice", "variant": "", "scheme": "header", "value": SECRET}


def refuse(request, asked):
    if "long" in request.path:
        return 403, {}, b"y" * 1025
    if "whole" in request.path:
        return 403, {}, b"y" * 1024
    return 403, {"Seen": request.headers.get("X-Key", "nothing")}, f"nobody signs in with {SECRET} at {request.path}".encode()


def fact(answer):
    seen = answer["result"]["fact"]
    text = seen["body_text"].replace("y" * 1024, "1024 y")
    return f"seen {seen['headers'].get('seen')}, cut {seen['body_truncated']}: {json.dumps(text)}"


far = Driver("ws", {}, {"base_url": f"ws://127.0.0.1:{closed_port()}"}, {})
show("ws no server", far.call("connect", {"path": "/live", "auth": "query:key"}, ALICE))
far.end()
near = Driver("ws", {}, {"base_url": f"ws://127.0.0.1:{serve_http(refuse)}"}, {})
show("ws query", fact(near.call("connect", {"path": "/live", "auth": "query:key"}, ALICE)))
show("ws header", fact(near.call("connect", {"path": "/live", "auth": "header:X-Key"}, ALICE)))
show("ws long", fact(near.call("connect", {"path": "/long", "auth": "header:X-Key"}, ALICE)))
show("ws whole", fact(near.call("connect", {"path": "/whole", "auth": "header:X-Key"}, ALICE)))
near.end()
mcp = Driver("mcp", {}, {"base_url": f"http://127.0.0.1:{closed_port()}", "user_agent": "proctor-selfcheck/0"}, {})
show("mcp no server", mcp.ready())
mcp.end()
