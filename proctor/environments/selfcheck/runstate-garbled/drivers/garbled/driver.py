import json
import sys
import time

PROTOCOL = 2

OPERATIONS = [{
    "name": "answer",
    "kind": "observe",
    "args_schema": {
        "type": "object",
        "properties": {"then": {"type": "string"}},
        "required": ["then"],
        "additionalProperties": False,
    },
    "fact_schema": {"type": "object", "properties": {"answered": {"type": "boolean"}}},
    "opens_handle": False,
    "uses_handle": False,
    "credential": "none",
}]


class Driver:
    def hello(self, params):
        return {"name": "garbled", "version": "0.1.0", "protocol": PROTOCOL, "operations": OPERATIONS,
                "policy_schema": {"type": "object", "additionalProperties": False},
                "connection_schema": {"type": ["object", "null"], "additionalProperties": False}}

    def configure(self, params):
        return {"entries": []}

    def validate(self, params):
        return {"problems": [], "refs": [], "targets": ["garbled"]}

    def ready(self, params):
        return {"ready": True, "detail": "the garbled driver answers", "lasting": False}

    def prove(self, params):
        return {"proofs": [{"name": "garbled", "status": "unproven", "detail": "the garbled driver reads nothing"}]}

    def call(self, params):
        if params["args"]["then"] == "stay":
            print("the store is full", file=sys.stderr, flush=True)
            print("no answer", flush=True)
            time.sleep(600)
        print("no answer", flush=True)
        time.sleep(0.05)
        sys.exit("the store is gone")

    def close(self, params):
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
