import importlib.util
import json
import os
import sys
import time

OPERATIONS = [{
    "name": name,
    "kind": "observe",
    "args_schema": {"type": "object"},
    "fact_schema": {"type": "object"},
    "opens_handle": False,
    "uses_handle": False,
    "credential": "none",
} for name in ("translate", "run")]

HELLO = {
    "name": "python",
    "version": "0.1.0",
    "protocol": 2,
    "operations": OPERATIONS,
    "policy_schema": None,
    "connection_schema": None,
}


def answer(root, name):
    path = os.path.join(root, "answers", name + ".json")
    if not os.path.exists(path):
        return None
    with open(path, encoding="utf-8") as f:
        return f.read().replace("\n", " ")


def translate(args):
    file, name = args["function"].split(":")
    if name == "stops":
        print("the reader gave up", file=sys.stderr)
        sys.exit(3)
    if name == "hangs":
        time.sleep(600)
    if name == "fails":
        raise ValueError("line 7 has a decorator \x1b[31m\u202e@cache")
    text = answer(args["root"], name)
    if text is None:
        return json.dumps({"missing": f"{file} has no function {name}"})
    return text


def called(function, case):
    memories = [[int(n) for n in m] for m in case["memories"] or []]
    given = [int(v) for v in case["values"]] + memories
    try:
        result = function(*given[:function.__code__.co_argcount])
    except ZeroDivisionError:
        return {"panic": "division by zero"}
    except IndexError:
        return {"panic": "outside"}
    return {"values": [str(int(result))], "memories": [[str(n) for n in m] for m in memories]}


def run(args):
    file, name = args["function"].split(":")
    canned = answer(args["root"], name + "-outcomes")
    if canned is not None:
        return canned
    spec = importlib.util.spec_from_file_location("source", os.path.join(args["root"], file))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return json.dumps({"outcomes": [called(getattr(module, name), c) for c in args["cases"]]})


def reply(request):
    method, params = request["method"], request["params"]
    if method == "hello":
        return json.dumps(HELLO)
    if method == "configure":
        return '{"entries": []}'
    if method == "call":
        fact = {"translate": translate, "run": run}[params["op"]](params["args"])
        return '{"fact": ' + fact + ', "evidence": {"summary": "read", "duration_ms": 0}}'
    return "{}"


for line in sys.stdin:
    request = json.loads(line)
    head = '{"jsonrpc": "2.0", "id": ' + str(request["id"])
    try:
        print(head + ', "result": ' + reply(request) + "}", flush=True)
    except ValueError as e:
        error = {"code": 1, "message": str(e), "data": {"cause": "query_error"}}
        print(head + ', "error": ' + json.dumps(error) + "}", flush=True)
    if request["method"] == "shutdown":
        break
