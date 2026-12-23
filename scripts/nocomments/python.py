import ast
import io
import re
import sys
import tokenize

DOES_SOMETHING = (ast.Call, ast.Await, ast.Yield, ast.YieldFrom, ast.NamedExpr)
INTERPRETER = re.compile(r"#!/\S+( \S+)?")

source = sys.stdin.buffer.read()
lines = set()
for token in tokenize.tokenize(io.BytesIO(source).readline):
    if token.type == tokenize.COMMENT and not (token.start == (1, 0) and INTERPRETER.fullmatch(token.string)):
        lines.add(token.start[0])
for node in ast.walk(ast.parse(source)):
    if isinstance(node, ast.Expr):
        inside = list(ast.walk(node.value))
        holds_text = any(isinstance(part, ast.Constant) and isinstance(part.value, (str, bytes)) for part in inside)
        if holds_text and not any(isinstance(part, DOES_SOMETHING) for part in inside):
            lines.add(node.lineno)
for line in sorted(lines):
    print(line)
