import ast
import importlib.util
import json
import os
import queue
import sys
import threading

PROTOCOL = 3
NUMBER = 64
WIDEST = 128
PANIC = "division by zero"
CALL = {
    "type": "object",
    "properties": {"root": {"type": "string"}, "function": {"type": "string"}, "cases": {"type": "array"}},
    "required": ["root", "function"],
    "additionalProperties": False,
}
ORDER = {ast.Lt: ("lt", False), ast.LtE: ("le", False), ast.Gt: ("lt", True), ast.GtE: ("le", True)}
LETTERS = {ast.Add: "+", ast.Sub: "-", ast.Mult: "*", ast.FloorDiv: "//", ast.Mod: "%"}


class Unsupported(Exception):
    def __init__(self, what, node):
        super().__init__(what)
        self.what = what
        self.line = node.lineno


class Missing(Exception):
    pass


def type_name(bits):
    return f"int{bits}" if bits else "bool"


def const(number, bits):
    return {"op": "const", "type": type_name(bits), "number": str(number)}


def read(name):
    return {"op": "var", "name": name}


def apply(op, *args):
    return {"op": op, "args": list(args)}


def widen(value, bits):
    expr, have = value
    return expr if have == bits else {"op": "convert", "type": type_name(bits), "args": [expr]}


class Reader:
    def __init__(self, file, node):
        self.file = file
        self.node = node
        self.steps = []
        self.names = {}
        self.count = 0
        self.returned = []

    def step(self, node, kind, **members):
        step = {"kind": kind, "file": self.file, "line": node.lineno, **members}
        self.steps.append(step)
        return step

    def fresh(self, name):
        self.count += 1
        return f"{name}.{self.count}"

    def store(self, node, name, value):
        expr, bits = value
        fresh = self.fresh(name)
        self.step(node, "assign", targets=[{"name": fresh, "type": type_name(bits)}], values=[expr])
        return read(fresh), bits

    def inside(self, work):
        outer, self.steps = self.steps, []
        result = work()
        inner, self.steps = self.steps, outer
        return inner, result

    def function(self):
        node = self.node
        a = node.args
        if node.decorator_list or a.vararg or a.kwarg or a.kwonlyargs or a.defaults:
            raise Unsupported("a function with a decorator, a default or a starred parameter", node)
        for p in a.posonlyargs + a.args:
            self.names[p.arg] = read(p.arg), self.annotated(p, p.annotation)
        self.result = self.annotated(node, node.returns)
        if self.block(node.body):
            raise Unsupported("a path that ends without a return", node.body[-1])
        widest = max((bits for _, (_, bits) in self.returned), default=self.result)
        for step, value in self.returned:
            step["values"] = [widen(value, widest)]
        return self.steps, widest

    def annotated(self, node, annotation):
        if isinstance(annotation, ast.Name) and annotation.id in ("int", "bool"):
            return NUMBER if annotation.id == "int" else 0
        raise Unsupported("a parameter or result not annotated as int or bool", node)

    def block(self, body):
        return all(self.statement(s) for s in body)

    def statement(self, s):
        if isinstance(s, ast.Return) and s.value:
            value = self.expr(s.value)
            if bool(value[1]) != bool(self.result):
                raise Unsupported("a return of another type than annotated", s)
            self.returned.append((self.step(s, "return"), value))
            return False
        if isinstance(s, ast.Assign) and len(s.targets) == 1 and isinstance(s.targets[0], ast.Name):
            self.names[s.targets[0].id] = self.store(s, s.targets[0].id, self.expr(s.value))
            return True
        if isinstance(s, ast.AugAssign) and isinstance(s.target, ast.Name):
            value = self.binary(s, s.op, self.name(s.target), self.expr(s.value))
            self.names[s.target.id] = self.store(s, s.target.id, value)
            return True
        if isinstance(s, ast.If):
            return self.branch(s)
        if isinstance(s, ast.Pass):
            return True
        raise Unsupported(f"the statement {type(s).__name__}", s)

    def branch(self, s):
        condition = self.truth(s.test)
        before = dict(self.names)
        then, goes_on = self.inside(lambda: self.block(s.body))
        after_then, self.names = self.names, dict(before)
        other, goes_on_too = self.inside(lambda: self.block(s.orelse))
        if goes_on and goes_on_too:
            self.names = self.join(s, then, after_then, other, self.names)
        elif goes_on:
            self.names = after_then
        self.step(s, "branch", condition=condition, then=then, **{"else": other})
        return goes_on or goes_on_too

    def join(self, s, then, first, other, second):
        names = {}
        for name in [n for n in first if n in second]:
            a, b = first[name], second[name]
            if a == b:
                names[name] = a
                continue
            if bool(a[1]) != bool(b[1]):
                continue
            bits = max(a[1], b[1])
            fresh = self.store(s, name, (const(0, bits), bits))[0]["name"]
            for steps, value in ((then, a), (other, b)):
                steps.append({
                    "kind": "assign", "file": self.file, "line": s.lineno,
                    "targets": [{"name": fresh, "type": type_name(bits)}], "values": [widen(value, bits)],
                })
            names[name] = read(fresh), bits
        return names

    def name(self, e):
        if e.id not in self.names:
            raise Unsupported(f"the name {e.id}, which isn't a parameter or a variable set on every path,", e)
        return self.names[e.id]

    def truth(self, e):
        expr, bits = self.expr(e)
        if bits:
            raise Unsupported("a number used as a truth value", e)
        return expr

    def expr(self, e):
        if isinstance(e, ast.Constant) and type(e.value) is bool:
            return const(int(e.value), 0), 0
        if isinstance(e, ast.Constant) and type(e.value) is int:
            bits = self.fits(e, e.value.bit_length() + 1)
            return const(e.value, bits), bits
        if isinstance(e, ast.Name):
            return self.name(e)
        if isinstance(e, ast.BinOp):
            return self.binary(e, e.op, self.expr(e.left), self.expr(e.right))
        if isinstance(e, ast.UnaryOp) and isinstance(e.op, ast.Not):
            return apply("not", self.truth(e.operand)), 0
        if isinstance(e, ast.UnaryOp) and isinstance(e.op, ast.USub):
            value = self.number(e, self.expr(e.operand))
            bits = self.fits(e, value[1] + 1)
            return apply("neg", widen(value, bits)), bits
        if isinstance(e, ast.BoolOp):
            return self.short(e), 0
        if isinstance(e, ast.Compare) and len(e.ops) == 1:
            return self.compare(e, e.ops[0], self.expr(e.left), self.expr(e.comparators[0])), 0
        if isinstance(e, ast.Call):
            raise Unsupported(f"a call of {ast.unparse(e.func)}", e)
        raise Unsupported(f"the expression {ast.unparse(e)}", e)

    def fits(self, e, bits):
        if bits > WIDEST:
            raise Unsupported(f"a number that can need more than {WIDEST} bits", e)
        return bits

    def number(self, e, value):
        if not value[1]:
            raise Unsupported("a truth value used as a number", e)
        return value

    def compare(self, e, op, a, b):
        if bool(a[1]) != bool(b[1]):
            raise Unsupported("a comparison of a number with a truth value", e)
        bits = max(a[1], b[1])
        left, right = widen(a, bits), widen(b, bits)
        if isinstance(op, ast.Eq):
            return apply("eq", left, right)
        if isinstance(op, ast.NotEq):
            return apply("not", apply("eq", left, right))
        if type(op) not in ORDER or not bits:
            raise Unsupported(f"the comparison {ast.unparse(e)}", e)
        name, swapped = ORDER[type(op)]
        return apply(name, right, left) if swapped else apply(name, left, right)

    def short(self, e):
        op = "and" if isinstance(e.op, ast.And) else "or"
        value = self.truth(e.values[0])
        for right in e.values[1:]:
            steps, y = self.inside(lambda right=right: self.truth(right))
            if not steps:
                value = apply(op, value, y)
                continue
            value, _ = self.store(e, "short", (value, 0))
            target = {"name": value["name"], "type": "bool"}
            steps.append({"kind": "assign", "file": self.file, "line": e.lineno, "targets": [target], "values": [y]})
            needed = value if op == "and" else apply("not", value)
            self.step(e, "branch", condition=needed, then=steps)
        return value

    def binary(self, e, op, a, b):
        a, b = self.number(e, a), self.number(e, b)
        if type(op) not in LETTERS:
            raise Unsupported(f"the operator {type(op).__name__}", e)
        letter = LETTERS[type(op)]
        if letter in ("//", "%"):
            return self.divide(e, letter, a, b)
        bits = self.fits(e, a[1] + b[1] if letter == "*" else max(a[1], b[1]) + 1)
        return apply({"+": "add", "-": "sub", "*": "mul"}[letter], widen(a, bits), widen(b, bits)), bits

    def divide(self, e, letter, a, b):
        bits = self.fits(e, max(a[1], b[1]) + 1)
        x, _ = self.store(e, "divided", (widen(a, bits), bits))
        y, _ = self.store(e, "divisor", (widen(b, bits), bits))
        zero = const(0, bits)
        self.step(e, "branch", condition=apply("eq", y, zero), then=[
            {"kind": "panic", "file": self.file, "line": e.lineno, "what": PANIC},
        ])
        rest, _ = self.store(e, "rest", (apply("rem", x, y), bits))
        signs = apply("eq", apply("lt", rest, zero), apply("lt", y, zero))
        down = apply("and", apply("not", apply("eq", rest, zero)), apply("not", signs))
        if letter == "//":
            cut = apply("div", x, y)
            return apply("choose", down, apply("sub", cut, const(1, bits)), cut), bits
        return apply("choose", down, apply("add", rest, y), rest), bits


def find(root, function):
    file, _, name = function.rpartition(":")
    path = os.path.join(root, file)
    if not os.path.isfile(path):
        raise Missing(f"there is no file {file}")
    with open(path, encoding="utf-8") as f:
        tree = ast.parse(f.read(), file)
    found = [n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == name]
    if not found:
        raise Missing(f"{file} has no function {name}")
    return path, file, name, found[-1]


def translate(args):
    try:
        _, file, _, node = find(args["root"], args["function"])
    except Missing as e:
        return {"missing": str(e)}
    reader = Reader(file, node)
    result = 0 if isinstance(node.returns, ast.Name) and node.returns.id == "bool" else NUMBER
    try:
        steps, result = reader.function()
    except Unsupported as e:
        steps = [{"kind": "unsupported", "file": file, "line": e.line, "what": e.what}]
    params = [(p.arg, 0 if isinstance(p.annotation, ast.Name) and p.annotation.id == "bool" else NUMBER)
              for p in node.args.posonlyargs + node.args.args]
    return {"function": {
        "assumes": assumed(params),
        "params": [{"name": name, "type": type_name(bits)} for name, bits in params],
        "results": [{"name": "result", "type": type_name(result)}],
        "steps": steps,
    }}


def assumed(params):
    numbers = [name for name, bits in params if bits]
    truths = [name for name, bits in params if not bits]
    said = []
    if numbers:
        verb = "lie" if len(numbers) > 1 else "lies"
        said.append(f"{' and '.join(numbers)} {verb} between -2^63 and 2^63-1")
    if truths:
        said.append(f"{' and '.join(truths)} {'are' if len(truths) > 1 else 'is'} True or False")
    return ", and ".join(said) or "nothing"


def run(args):
    path, _, name, node = find(args["root"], args["function"])
    spec = importlib.util.spec_from_file_location("proved", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    function = getattr(module, name)
    kinds = [p.annotation.id for p in node.args.posonlyargs + node.args.args]
    return {"outcomes": [outcome(function, kinds, node.returns.id, c["values"]) for c in args["cases"]]}


def outcome(function, kinds, returns, values):
    if len(values) != len(kinds):
        raise ValueError(f"the function takes {len(kinds)} values, and the case has {len(values)}")
    given = [int(v) if kind == "int" else v == "1" for kind, v in zip(kinds, values)]
    try:
        result = function(*given)
    except ZeroDivisionError:
        return {"panic": PANIC}
    if type(result).__name__ != returns:
        raise TypeError(f"the function returned {result!r}, which is no {returns}")
    return {"values": [str(int(result))]}


def operation(name):
    return {
        "name": name, "kind": "observe", "args_schema": CALL, "fact_schema": {"type": "object"},
        "opens_handle": False, "uses_handle": False, "credential": "none",
    }


def answer(method, params):
    if method == "hello":
        return {
            "name": "python", "version": "0.1.0", "protocol": PROTOCOL,
            "operations": [operation("translate"), operation("run")],
            "policy_schema": None, "connection_schema": None,
        }
    if method == "configure":
        return {"entries": []}
    if method == "validate":
        return {"problems": [], "refs": [], "targets": []}
    if method == "ready":
        return {"ready": True, "detail": "it reads files", "lasting": False}
    if method == "prove":
        return {"proofs": []}
    if method == "call":
        fact = {"translate": translate, "run": run}[params["op"]](params["args"])
        return {"fact": fact, "evidence": {"summary": params["op"] + " " + params["args"]["function"], "duration_ms": 0}}
    return {}


def failure(method, e):
    if method == "hello":
        return {"code": -32602, "message": str(e), "data": {"cause": "invalid_request", "lasting": True}}
    return {"code": 1, "message": f"{type(e).__name__}: {e}", "data": {"cause": "query_error", "lasting": False}}


def take(requests, waiting):
    for line in requests:
        waiting.put(line)
    os._exit(0)


def main():
    sys.dont_write_bytecode = True
    out = os.fdopen(os.dup(1), "w", encoding="utf-8")
    requests = os.fdopen(os.dup(0), "rb")
    os.dup2(2, 1)
    with open(os.devnull) as nothing:
        os.dup2(nothing.fileno(), 0)
    waiting = queue.Queue()
    threading.Thread(target=take, args=(requests, waiting), daemon=True).start()
    while True:
        request = json.loads(waiting.get())
        method, params = request["method"], request.get("params") or {}
        reply = {"jsonrpc": "2.0", "id": request["id"]}
        try:
            if method == "hello" and params["protocol"] != PROTOCOL:
                raise ValueError(f"the core speaks protocol {params['protocol']}; this driver speaks protocol {PROTOCOL}")
            reply["result"] = answer(method, params)
        except Exception as e:
            reply["error"] = failure(method, e)
        print(json.dumps(reply), file=out, flush=True)
        if method == "shutdown":
            return


main()
