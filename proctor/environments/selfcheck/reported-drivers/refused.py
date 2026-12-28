import json, sys

from sims import ask, logged

SECRET = "invented-key-1"


def called(*ids):
    return {"role": "assistant", "content": [{"type": "tool_use", "id": i, "name": "pay", "input": {}} for i in ids]}


def answered(call):
    return {"type": "tool_result", "tool_use_id": call}


def anthropic(*messages):
    return "anthropic", {"model": "m", "max_tokens": 1, "messages": list(messages)}


def responses(kind):
    return "responses", {"input": [{"role": "user", "content": [{"type": kind}]}]}


ASKED = {"role": "user", "content": "go"}
REQUESTS = [
    anthropic({"role": "user", "content": [answered(SECRET)]}),
    anthropic({"role": "user", "content": [answered({"id": SECRET})]}),
    anthropic(ASKED, called(SECRET), called("b"), {"role": "system", "content": "stop"}),
    anthropic(ASKED, called(SECRET, "b"), {"role": "user", "content": [answered("b")]}),
    anthropic(ASKED, called("b"), {"role": "user", "content": [{"type": SECRET}, answered("b")]}),
    responses(SECRET),
    responses([SECRET]),
    ("prompts", responses(SECRET)[1]),
]
PATHS = {"http": "[messages.content.id, messages.content.tool_use_id, messages.content.type, input.content.type]", "http, nothing hidden": "[other]"}


def http(at):
    for path, body in REQUESTS:
        ask(f"http://127.0.0.1:{at}/{path}", json.dumps(body).encode())


def routes(paths):
    return f"""version: 1
redact: {{ json_paths: {paths} }}
routes:
  - {{ id: anthropic, match: {{ method: POST, path: /anthropic }}, validate: anthropic, respond: {{ json: {{}} }} }}
  - {{ id: responses, match: {{ method: POST, path: /responses }}, validate: openai_responses, respond: {{ json: {{}} }} }}
  - {{ id: prompts, match: {{ method: POST, path: /prompts, openai_responses: {{ prompt_matches: go }} }}, respond: {{ json: {{}} }} }}
"""


for hidden, paths in PATHS.items():
    for _, entries, printed in logged(sys.argv[1], "", {"http": (http, routes(paths))}):
        for entry in entries:
            print(f"{hidden}: {entry.get('refused')}")
        print(f"{hidden}: the log and the printed messages hold the secret {(json.dumps(entries) + printed).count(SECRET)} times")
