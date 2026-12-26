import json
import os
import sys

NUMBER, TRUTH, MEMORY = "int64", "bool", "int64[]"
PLACE = {"file": "shop/price.py", "line": 3}
PRICES = ["start of prices", "length of prices", "room of prices", "prices is set"]
KEPT = ["start of kept", "length of kept", "room of kept", "kept is set"]
KINDS = [NUMBER, NUMBER, NUMBER, TRUTH]
LONGEST = 1 << 40


def read(name):
    return {"op": "var", "name": name}


def number(n):
    return {"op": "const", "type": NUMBER, "number": str(n)}


def apply(op, *args):
    return {"op": op, "args": list(args)}


def step(kind, **members):
    return {"kind": kind, **PLACE, **members}


def assign(*pairs):
    return step("assign", targets=[{"name": n, "type": t} for n, t, _ in pairs], values=[v for _, _, v in pairs])


def named(names, kinds):
    return [{"name": n, "type": k} for n, k in zip(names, kinds)]


def listed(name, parts):
    start, length, room, is_set = parts
    return {"name": name, "start": start, "length": length, "capacity": room, "set": is_set, "most": LONGEST, "items": [{"memory": "numbers"}]}


def rooms(how, length):
    more = apply("add", length, number(1))
    return {
        "tight": [more, more],
        "short": [more, number(2)],
        "limited": [more, number(1000)],
        "negative": [apply("sub", length, number(1)), number(LONGEST)],
        "claimed": [more, number(1000)],
        "large": [apply("choose", apply("lt", length, number(1000)), more, number(1 << 60)), number(LONGEST)],
    }.get(how, [more, number(LONGEST)])


def before(how):
    ahead = {
        "claimed": apply("choose", apply("lt", number(1000), read(PRICES[1])), number(1 << 32), number(0)),
    }.get(how)
    if ahead is None:
        return []
    return [step("room", targets=named(["ahead", "size ahead"], [NUMBER, NUMBER]), values=[ahead, ahead])]


def afar(how):
    if how != "afar":
        return []
    return [assign(("numbers", MEMORY, apply("put", read("numbers"), number(LONGEST), number(7))))]


def translation(how):
    start, length, room, is_set = map(read, KEPT)
    new, price = read("new"), read("price")
    grown = apply("copy", read("numbers"), new, read("numbers"), start, length)
    append = [
        step("room", targets=named(["new", "more"], [NUMBER, NUMBER]), values=rooms(how, length)),
        assign(("numbers", MEMORY, apply("put", grown, apply("add", new, length), price)),
               (KEPT[0], NUMBER, new), (KEPT[1], NUMBER, apply("add", length, number(1))), (KEPT[2], NUMBER, read("more"))),
    ]
    turns = read("turns")
    none = [*[(n, k, number(0) if k == NUMBER else {"op": "const", "type": TRUTH, "number": "1"}) for n, k in zip(KEPT, KINDS)], ("turns", NUMBER, number(0))]
    loop = step("loop", condition=apply("lt", turns, read(PRICES[1])), body=[
        assign(("price", NUMBER, apply("item", read("numbers"), apply("add", read(PRICES[0]), turns)))),
        step("branch", condition=apply("lt", price, read("limit")), then=append),
    ], loop={
        "line": "for price in prices",
        "after": [assign(("turns", NUMBER, apply("add", turns, number(1))))],
        "left": apply("sub", read(PRICES[1]), turns),
        "variables": named([*PRICES, "limit", *KEPT, "turns"], [*KINDS, NUMBER, *KINDS, NUMBER]),
        "lists": [listed("prices", PRICES), listed("kept", KEPT)],
    })
    return {
        "assumes": "limit and every price lie between -2^63 and 2^63-1",
        "params": named([*PRICES, "limit"], [*KINDS, NUMBER]),
        "results": named(["start of result", "length of result", "room of result", "result is set"], KINDS),
        "memories": [{"name": "numbers", "type": MEMORY}], "free": "free",
        "given": [listed("prices", PRICES)],
        "returned": [listed("result", ["start of result", "length of result", "room of result", "result is set"])],
        "steps": [
            step("branch", condition=apply("not", read(PRICES[3])), then=[step("panic", what="TypeError")]),
            assign(*none), *before(how), *afar(how), loop, step("return", values=[start, length, room, is_set]),
        ],
    }


def words(numbers):
    return [str(n) for n in numbers]


def outcome(function, case):
    start, length, room, is_set, limit = map(int, case["values"])
    memory = case["memories"][0]
    prices = [int(n) for n in memory[start:start + length]] if is_set else None
    turns = []

    def watch(frame, event, _):
        if event == "line" and frame.f_lineno == function.__code__.co_firstlineno + 3 and len(turns) < 64:
            kept = frame.f_locals["kept"]
            values = [start, length, room, is_set, limit, -1, len(kept), len(kept), 1, len(turns)]
            turns.append({"loop": 0, "values": words(values), "items": [words(prices), words(kept)], "memories": [memory]})
        return watch

    sys.settrace(lambda frame, *_: watch if frame.f_code is function.__code__ else None)
    try:
        kept = function(prices, limit)
    except TypeError:
        return {"panic": "TypeError"}
    finally:
        sys.settrace(None)
    return {"values": words([-1, len(kept), len(kept), 1]), "items": [words(kept)], "memories": [memory], "turns": turns}


def answer(op, args):
    file, how = args["function"].split(":")
    if op == "translate":
        return {"function": translation(how)}
    source = {}
    with open(os.path.join(args["root"], file), encoding="utf-8") as f:
        exec(compile(f.read(), file, "exec"), source)
    return {"outcomes": [outcome(source["below"], c) for c in args["cases"]]}


HELLO = {
    "name": "python", "version": "0.1.0", "protocol": 2, "policy_schema": None, "connection_schema": None,
    "operations": [{
        "name": name, "kind": "observe", "args_schema": {"type": "object"}, "fact_schema": {"type": "object"},
        "opens_handle": False, "uses_handle": False, "credential": "none",
    } for name in ("translate", "run")],
}

for line in sys.stdin:
    request = json.loads(line)
    method, params = request["method"], request["params"]
    result = {"hello": HELLO, "configure": {"entries": []}}.get(method, {})
    if method == "call":
        result = {"fact": answer(params["op"], params["args"]), "evidence": {"summary": "read", "duration_ms": 0}}
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
    if method == "shutdown":
        break
