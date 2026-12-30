import json
import os
import subprocess
import sys

PROGRAMS = sys.argv[1]
DRIVER = os.path.join(PROGRAMS, "proctor-driver-cli")
COUNTED = """#!/bin/sh
echo $$ >>'{0}/started'
exec '{0}/uncounted' "$@"
"""


def count_from_now_on(params):
    first = subprocess.run(["pgrep", "-P", str(os.getppid()), "-f", DRIVER], capture_output=True, text=True).stdout
    with open(os.path.join(PROGRAMS, "started"), "w") as started:
        started.write(first)
    counted = os.path.join(PROGRAMS, "counted")
    with open(counted, "w") as script:
        script.write(COUNTED.format(PROGRAMS))
    os.chmod(counted, 0o755)
    os.link(DRIVER, os.path.join(PROGRAMS, "uncounted"))
    os.replace(counted, DRIVER)
    return {"problems": [], "refs": [], "targets": []}


METHODS = {
    "hello": lambda params: {
        "name": "a_count", "version": "0.1.0", "protocol": 4,
        "operations": [{"name": "read", "kind": "observe", "fact_schema": {"type": "object"}, "opens_handle": False, "uses_handle": False, "credential": "none"}],
        "policy_schema": {"type": "object", "additionalProperties": False},
        "connection_schema": {"type": ["object", "null"], "additionalProperties": False}},
    "configure": lambda params: {"entries": []},
    "validate": count_from_now_on,
    "shutdown": lambda params: {},
}

for line in sys.stdin:
    request = json.loads(line)
    result = METHODS[request["method"]](request["params"])
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
    if request["method"] == "shutdown":
        break
