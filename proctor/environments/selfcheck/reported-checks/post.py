import json
import sys
import urllib.request

for size in sys.argv[2:]:
    body = json.dumps({"id": "x", "pad": "." * int(size)}).encode()
    urllib.request.urlopen(urllib.request.Request(f"http://127.0.0.1:{sys.argv[1]}/put", body, {"Content-Type": "application/json"}), timeout=20).read()
