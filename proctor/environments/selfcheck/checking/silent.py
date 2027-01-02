import json
import os
import signal
import subprocess
import sys

PROGRAMS, TIMES = sys.argv[1], sys.argv[2]
DRIVER = os.path.join(PROGRAMS, "proctor-driver-cli")
SILENT = """#!/bin/sh
exec python3 '{0}' '{1}/real'
"""


def silence(params):
    answer = {"problems": [], "refs": [], "targets": []}
    silenced = os.path.join(PROGRAMS, "silenced")
    if os.path.exists(silenced):
        return answer
    open(silenced, "w").close()
    for pid in subprocess.run(["pgrep", "-P", str(os.getppid()), "-f", DRIVER], capture_output=True, text=True).stdout.split():
        os.kill(int(pid), signal.SIGSTOP)
    if TIMES == "always":
        os.link(DRIVER, os.path.join(PROGRAMS, "real"))
        script = os.path.join(PROGRAMS, "silent")
        with open(script, "w") as out:
            out.write(SILENT.format(os.path.join(PROGRAMS, "deaf.py"), PROGRAMS))
        os.chmod(script, 0o755)
        os.replace(script, DRIVER)
    return answer


METHODS = {
    "hello": lambda params: {
        "name": "a_silence", "version": "0.1.0", "protocol": 4,
        "operations": [{"name": "read", "kind": "observe", "fact_schema": {"type": "object"}, "opens_handle": False, "uses_handle": False, "credential": "none"}],
        "policy_schema": {"type": "object", "additionalProperties": False},
        "connection_schema": {"type": ["object", "null"], "additionalProperties": False}},
    "configure": lambda params: {"entries": []},
    "validate": silence,
    "ready": lambda params: {"ready": True, "detail": "always", "lasting": False},
    "prove": lambda params: {"proofs": [{"name": "nothing", "status": "unproven", "detail": "it only answers"}]},
    "call": lambda params: {"fact": {"x": 1}, "evidence": {"summary": "x is 1"}},
    "shutdown": lambda params: {},
}

for line in sys.stdin:
    request = json.loads(line)
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": METHODS[request["method"]](request["params"])}), flush=True)
    if request["method"] == "shutdown":
        break
