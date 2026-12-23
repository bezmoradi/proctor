import ast
import io
import sys
import tokenize

source = sys.stdin.buffer.read()
lines = set()
for token in tokenize.tokenize(io.BytesIO(source).readline):
    if token.type == tokenize.COMMENT and not (token.start == (1, 0) and token.string.startswith("#!")):
        lines.add(token.start[0])
for node in ast.walk(ast.parse(source)):
    for field in ("body", "orelse", "finalbody"):
        for statement in getattr(node, field, []) if isinstance(getattr(node, field, None), list) else []:
            if isinstance(statement, ast.Expr) and isinstance(statement.value, ast.Constant) and isinstance(statement.value.value, (str, bytes)):
                lines.add(statement.lineno)
for line in sorted(lines):
    print(line)
