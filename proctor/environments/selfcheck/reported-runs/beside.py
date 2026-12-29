import glob
import json
import os
import sys
import time

FOLDER, PEERS, PLACE, HOW = sys.argv[1:]
NAME = os.path.basename(os.getcwd())

OPERATIONS = [{
    "name": "read",
    "kind": "observe",
    "args_schema": None,
    "fact_schema": {"type": "object", "properties": {"said": {"type": "string"}}},
    "opens_handle": False,
    "uses_handle": False,
    "credential": "none",
}]


def turn(what, who):
    mine = len(glob.glob(f"{FOLDER}/{what}-{who}-*")) + 1
    open(f"{FOLDER}/{what}-{who}-{mine}", "w").close()
    return mine


def meet(what, who, peers, mine):
    until = time.monotonic() + 8
    while not all(os.path.exists(f"{FOLDER}/{what}-{peer}-{mine}") for peer in peers):
        if time.monotonic() > until:
            with open(f"{FOLDER}/alone", "a") as f:
                f.write(f"{who} was alone at {what}\n")
            return
        time.sleep(0.02)


def together(what):
    if PLACE == "drivers":
        meet(what, NAME, PEERS.split(","), turn(what, NAME))


def hello(params):
    with open(f"{FOLDER}/pid-{NAME}", "w") as f:
        f.write(str(os.getpid()))
    if HOW == "hangs":
        time.sleep(300)
    if HOW == "fails":
        time.sleep(1 if NAME == PEERS.split(",")[0] else 0)
        sys.exit(f"{NAME} can't start")
    together("hello")
    return {"name": "beside", "version": "0.1.0", "protocol": 4, "operations": OPERATIONS,
            "policy_schema": {"type": "object", "additionalProperties": False},
            "connection_schema": {"type": ["object", "null"], "properties": {"instance": {"type": "string"}}, "additionalProperties": False}}


def configure(params):
    if PLACE == "instances":
        who = params["connection"]["instance"]
        mine = turn("configure", who)
        if who == "1":
            mine -= 1
            if mine:
                open(f"{FOLDER}/again-1-{mine}", "w").close()
        else:
            open(f"{FOLDER}/again-2-{mine}", "w").close()
        if mine:
            meet("again", f"instance {who}", ["1", "2"], mine)
    return {"entries": []}


def shutdown(params):
    together("shutdown")
    return {}


METHODS = {
    "hello": hello,
    "configure": configure,
    "validate": lambda params: {"problems": [], "refs": [], "targets": []},
    "ready": lambda params: {"ready": True, "detail": "it answers", "lasting": False},
    "prove": lambda params: {"proofs": []},
    "call": lambda params: {"fact": {"said": "right"}, "evidence": {"summary": "said right", "duration_ms": 0}},
    "close": lambda params: {},
    "shutdown": shutdown,
}

for line in sys.stdin:
    if line.strip():
        request = json.loads(line)
        result = METHODS[request["method"]](request.get("params") or {})
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}) + "\n")
        sys.stdout.flush()
        if request["method"] == "shutdown":
            break
