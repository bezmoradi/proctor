import json
import sys
import time

PROTOCOL = 2

OPERATIONS = [{
    "name": "open",
    "kind": "act",
    "args_schema": {
        "type": "object",
        "properties": {"hold_close": {"type": "boolean"}},
        "required": ["hold_close"],
        "additionalProperties": False,
    },
    "fact_schema": {"type": "object", "properties": {"opened": {"type": "boolean"}}},
    "opens_handle": True,
    "uses_handle": False,
    "credential": "none",
}]


class Driver:
    def __init__(self):
        self.held = {}

    def hello(self, params):
        return {"name": "holder", "version": "0.1.0", "protocol": PROTOCOL, "operations": OPERATIONS,
                "policy_schema": {"type": "object", "additionalProperties": False},
                "connection_schema": {"type": ["object", "null"], "additionalProperties": False}}

    def configure(self, params):
        return {"entries": []}

    def validate(self, params):
        return {"problems": [], "refs": [], "targets": ["holder"]}

    def ready(self, params):
        return {"ready": True, "detail": "the holder driver answers", "lasting": False}

    def prove(self, params):
        return {"proofs": [{"name": "holder", "status": "unproven", "detail": "the holder driver opens handles that hold nothing"}]}

    def call(self, params):
        handle = "h-%d" % (len(self.held) + 1)
        self.held[handle] = params["args"]["hold_close"]
        return {"fact": {"opened": True}, "evidence": {"summary": "opened " + handle, "duration_ms": 0}, "handle": handle}

    def close(self, params):
        if self.held.pop(params["handle"], False):
            time.sleep(600)
        return {}


def answer(message_id, result):
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": message_id, "result": result}) + "\n")
    sys.stdout.flush()


def main():
    driver = Driver()
    methods = {"hello": driver.hello, "configure": driver.configure, "validate": driver.validate, "ready": driver.ready,
               "prove": driver.prove, "call": driver.call, "close": driver.close}
    for line in sys.stdin:
        if not line.strip():
            continue
        request = json.loads(line)
        if request["method"] == "shutdown":
            answer(request["id"], {})
            return
        answer(request["id"], methods[request["method"]](request.get("params") or {}))


if __name__ == "__main__":
    main()
