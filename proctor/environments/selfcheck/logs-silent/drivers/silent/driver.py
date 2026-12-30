import json
import sys
import time

HELLO = {
    "name": "silent", "version": "0.1.0", "protocol": 4,
    "operations": [{"name": "read", "kind": "observe", "fact_schema": {"type": "object"}, "opens_handle": False, "uses_handle": False, "credential": "none"}],
    "policy_schema": {"type": "object", "additionalProperties": False},
    "connection_schema": {"type": ["object", "null"], "additionalProperties": False}}
ANSWERS = {"hello": HELLO, "configure": {"entries": []}, "validate": {"problems": [], "refs": [], "targets": []}, "shutdown": {}}

silent_at = int(sys.argv[1])
unreadable_at = int(sys.argv[2])
asked = 0
for line in sys.stdin:
    request = json.loads(line)
    asked += request["method"] == "validate"
    answer = ANSWERS[request["method"]]
    if request["method"] == "validate" and asked == silent_at:
        time.sleep(600)
    if request["method"] == "validate" and asked == unreadable_at:
        answer = {"problems": "none"}
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": answer}), flush=True)
    if request["method"] == "shutdown":
        break
