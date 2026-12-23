import json
import os
import sys
import urllib.error
import urllib.request

endpoint, path, kind, text = sys.argv[1:5]
extra = json.loads(sys.argv[5]) if len(sys.argv) > 5 else {}


def attributes(values):
    return [{"key": key, "value": value} for key, value in values]


record = {
    "timeUnixNano": "1767225600000000000",
    "severityNumber": 17,
    "severityText": "ERROR",
    "body": {"stringValue": text},
}
record.update(extra.get("record", {}))
if "attributes" in record:
    record["attributes"] = attributes(record["attributes"])
scope = extra.get("scope", {"name": "review"})
if "attributes" in scope:
    scope["attributes"] = attributes(scope["attributes"])
resource = [["service.name", {"stringValue": "review"}]] + extra.get("resource", [])
records = [{**record, **more} for more in extra.get("records", [{}])]
if path == "/v1/traces":
    span = {
        "traceId": "5b8efff798038103d269b633813fc60c",
        "spanId": os.urandom(8).hex(),
        "name": text,
        "startTimeUnixNano": "1767225600000000000",
        "endTimeUnixNano": "1767225601000000000",
    }
    span.update(extra.get("span", {}))
    payload = {
        "resourceSpans": [
            {
                "resource": {"attributes": attributes(resource)},
                "scopeSpans": [{"scope": scope, "spans": [span]}],
            }
        ]
    }
else:
    payload = {
        "resourceLogs": [
            {
                "resource": {"attributes": attributes(resource)},
                "scopeLogs": [{"scope": scope, "logRecords": records}],
            }
        ]
    }
body = json.dumps(payload).encode()
if kind == "broken":
    body = b"{"
headers = {
    "Content-Type": "application/grpc" if kind == "grpc" else "application/json",
    "Content-Encoding": "zstd" if kind == "zstd" else "identity",
}
request = urllib.request.Request(endpoint + path, data=body, headers=headers)
try:
    print(urllib.request.urlopen(request).status)
except urllib.error.HTTPError as refusal:
    print(refusal.code)
