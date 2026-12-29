import json
import sys
import time

HELLO = {
    "name": "silent", "version": "0.1.0", "protocol": 3,
    "operations": [{"name": "read", "kind": "observe", "fact_schema": {"type": "object"}, "opens_handle": False, "uses_handle": False, "credential": "none"}],
    "policy_schema": {"type": "object", "additionalProperties": False},
    "connection_schema": {"type": ["object", "null"], "additionalProperties": False}}
ANSWERS = {"hello": HELLO, "configure": {"entries": []}, "validate": {"problems": [], "refs": [], "targets": []}, "shutdown": {}}

asked = 0
for line in sys.stdin:
    request = json.loads(line)
    asked += request["method"] == "validate"
    if asked == 2:
        time.sleep(600)
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": ANSWERS[request["method"]]}), flush=True)
    if request["method"] == "shutdown":
        break
