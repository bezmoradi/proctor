import http.client
import json
import os
import re
import sys

folder, what = sys.argv[1:]
with open(os.path.join(folder, "http.log")) as log:
    port = re.search(r"listening on http://127\.0\.0\.1:(\d+)", log.read()).group(1)
connection = http.client.HTTPConnection("127.0.0.1", int(port))
question = json.dumps({"model": "m-fixture", "max_tokens": 16, "messages": [{"role": "user", "content": "hello"}]})


def ask(path):
    connection.request("POST", path, question, {"Content-Type": "application/json"})
    answer = connection.getresponse()
    answer.read()
    return answer.status


if what == "many":
    print("statuses", sorted({ask("/v1/messages") for _ in range(10050)}))
else:
    print("status", ask("/keyed/v1/messages?token=HIDDEN.value"))
