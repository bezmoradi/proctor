import json
import os
import sys

PROTOCOL = 2
CRASH = ""
DOWN = ""

OPERATIONS = [{
    "name": "read",
    "kind": "observe",
    "args_schema": {"type": "object", "properties": {"what": {"type": "string"}}, "required": ["what"], "additionalProperties": False},
    "fact_schema": {"type": "object", "properties": {"said": {"type": "string"}}},
    "opens_handle": False,
    "uses_handle": False,
    "credential": "none",
}]


def hello(params):
    return {"name": "reader", "version": "0.1.0", "protocol": PROTOCOL, "operations": OPERATIONS,
            "policy_schema": {"type": "object", "additionalProperties": False},
            "connection_schema": {"type": ["object", "null"], "additionalProperties": False}}


def prove(params):
    return {"proofs": [{"name": "reader", "status": "failed" if os.path.exists(DOWN) else "proven", "detail": "it answers"}]}


def call(params):
    if os.path.exists(CRASH):
        open(DOWN, "w").close()
        os._exit(1)
    said = params["args"]["what"]
    return {"fact": {"said": said}, "evidence": {"summary": "said " + said, "duration_ms": 0}}


METHODS = {
    "hello": hello,
    "configure": lambda params: {"entries": []},
    "validate": lambda params: {"problems": [], "refs": [], "targets": []},
    "ready": lambda params: {"ready": True, "detail": "it answers", "lasting": False},
    "prove": prove,
    "call": call,
    "close": lambda params: {},
    "shutdown": lambda params: {},
}

for line in sys.stdin:
    if line.strip():
        request = json.loads(line)
        result = METHODS[request["method"]](request.get("params") or {})
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}) + "\n")
        sys.stdout.flush()
        if request["method"] == "shutdown":
            break
