import json
import os
import sys

RUNS = 2

OPERATIONS = [{
    "name": "read",
    "kind": "observe",
    "args_schema": {
        "type": "object",
        "properties": {"n": {"type": "string"}},
        "required": ["n"],
        "additionalProperties": False,
    },
    "fact_schema": {"type": "object", "properties": {"outcome": {"type": "string"}}},
    "opens_handle": False,
    "uses_handle": False,
    "credential": "none",
}]

RESULTS = {
    "hello": {"name": "tiring", "version": "0.1.0", "protocol": 2, "operations": OPERATIONS,
              "policy_schema": {"type": "object", "additionalProperties": False},
              "connection_schema": {"type": ["object", "null"], "properties": {"runs": {"type": "string"}}, "additionalProperties": False}},
    "configure": {"entries": []},
    "validate": {"problems": [], "refs": [], "targets": []},
    "ready": {"ready": True, "detail": "the tiring driver answers", "lasting": False},
    "prove": {"proofs": [{"name": "tiring", "status": "unproven", "detail": "the tiring driver reads nothing"}]},
    "call": {"fact": {"outcome": "refused"}, "evidence": {"summary": "read", "duration_ms": 0}},
    "shutdown": {},
}

runs = ""
for line in sys.stdin:
    request = json.loads(line)
    result = RESULTS[request["method"]]
    if request["method"] == "configure":
        runs = (request["params"].get("connection") or {}).get("runs", "")
    if request["method"] == "ready":
        with open(runs, "a", encoding="utf-8") as log:
            log.write("run\n")
        if os.path.getsize(runs) > RUNS * len("run\n"):
            result = {"ready": False, "detail": "the tiring driver has had enough", "lasting": True}
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
    if request["method"] == "shutdown":
        break
