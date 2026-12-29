import json
import os
import sys
import time

FIRST = ""
SLOW = ""

OPERATIONS = [{
    "name": "read",
    "kind": "observe",
    "args_schema": {"type": "object", "properties": {"what": {"type": "string"}, "map": {"type": "object"}}, "required": ["what"], "additionalProperties": False},
    "fact_schema": {"type": "object"},
    "opens_handle": False,
    "uses_handle": False,
    "credential": "none",
}]

FACTS = {
    "cut": {"items": [{"kind": "note", "value_text": "hello"}, {"kind": "note", "value_text": "the start", "value_truncated": True}]},
    "twins": {"items": [{"kind": "note", "value_text": "the start and more"}, {"kind": "note", "value_text": "the start", "value_truncated": True}]},
    "whole": {"items": [{"kind": "note", "value_text": "hello"}, {"kind": "note", "value_text": "the start"}]},
    "partial": {"items": [{"kind": "note", "value_text": "hello"}], "overflow": True, "overflow_reason": "it stopped at 1"},
    "nodes": {"items": [{"kind": "note", "value_text": "hello"}, {"kind": "list", "value_text": "the start"}], "more_text": "the start", "more_truncated": True},
    "names": {"first": "ALPHAVALUE", "second": "BETAVALUE"},
}


def hello(params):
    if SLOW and os.path.exists(SLOW):
        time.sleep(20)
    operation = dict(OPERATIONS[0])
    if FIRST:
        operation["redact"] = ["$.second" if os.path.exists(FIRST) else "$.first"]
    return {"name": "lists", "version": "0.1.0", "protocol": 3, "operations": [operation],
            "policy_schema": {"type": "object", "additionalProperties": False},
            "connection_schema": {"type": ["object", "null"], "additionalProperties": False}}


def call(params):
    args = params["args"]
    if args["what"] == "crash":
        open(FIRST, "w").close()
        os._exit(1)
    fact = {"keys": sorted(args["map"])} if "map" in args else FACTS[args["what"]]
    return {"fact": fact, "evidence": {"summary": "read " + args["what"], "duration_ms": 0}}


METHODS = {
    "hello": hello,
    "configure": lambda params: {"entries": []},
    "validate": lambda params: {"problems": [], "refs": ["one", "two"] if "map" in params["args"] else [], "targets": []},
    "ready": lambda params: {"ready": True, "detail": "it answers", "lasting": False},
    "prove": lambda params: {"proofs": [{"name": "lists", "status": "proven", "detail": "it answers"}]},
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
