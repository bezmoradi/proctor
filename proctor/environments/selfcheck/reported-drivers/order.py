import json
import sys
import threading
import urllib.error
import urllib.request

base, asked = sys.argv[1], int(sys.argv[2])


def ask(path, payload=None, method=None):
    data = None if payload is None else json.dumps(payload).encode()
    try:
        with urllib.request.urlopen(urllib.request.Request(base + path, data=data, method=method), timeout=20) as answer:
            return answer.read()
    except urllib.error.HTTPError as refused:
        sys.exit(f"{path}: {refused.code}: {refused.read().decode()}")


out_of_order = 0
for _ in range(asked):
    ask("/__proctor/reset", {}, "POST")
    answers = [{"status": 210 + n, "json": n} for n in range(40)]
    ask("/__proctor/faults", {"route": "r", "answers": answers})
    gate = threading.Barrier(len(answers))

    def one():
        gate.wait()
        ask("/r")

    threads = [threading.Thread(target=one) for _ in answers]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    entries = json.loads(ask("/__proctor/received"))["entries"]
    statuses = [e["status"] for e in entries if e["path"] == "/r"]
    if len(statuses) != len(answers):
        sys.exit(f"{len(statuses)} requests logged, not {len(answers)}")
    out_of_order += statuses != sorted(statuses)
print(f"out of order in {out_of_order} of {asked} rounds")
