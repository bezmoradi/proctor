import json
import os
import sys
import time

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
    "hello": {"name": "slow", "version": "0.1.0", "protocol": 3, "operations": OPERATIONS,
              "policy_schema": {"type": "object", "additionalProperties": False},
              "connection_schema": {"type": ["object", "null"], "properties": {"started": {"type": "string"}}, "additionalProperties": False}},
    "configure": {"entries": []},
    "validate": {"problems": [], "refs": [], "targets": []},
    "ready": {"ready": True, "detail": "the slow driver answers", "lasting": False},
    "prove": {"proofs": [{"name": "slow", "status": "unproven", "detail": "the slow driver reads nothing"}]},
    "call": {"fact": {"outcome": "refused"}, "evidence": {"summary": "read", "duration_ms": 0}},
    "shutdown": {},
}

started = ""
for line in sys.stdin:
    request = json.loads(line)
    if request["method"] == "configure":
        started = (request["params"].get("connection") or {}).get("started", "")
        if started and os.path.exists(started):
            time.sleep(5)
    if request["method"] == "prove":
        open(started, "w").close()
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": RESULTS[request["method"]]}), flush=True)
    if request["method"] == "shutdown":
        break
