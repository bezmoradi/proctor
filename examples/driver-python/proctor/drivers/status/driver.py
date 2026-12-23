import http.client
import json
import os
import queue
import re
import sys
import threading
import time
import urllib.parse
import urllib.request

PROTOCOL = 2
VERSION = "0.1.0"
MAX_BODY = 64 * 1024

OPERATIONS = [{
    "name": "get",
    "kind": "observe",
    "args_schema": {
        "type": "object",
        "properties": {"path": {"type": "string", "pattern": "^/"}},
        "required": ["path"],
        "additionalProperties": False,
    },
    "fact_schema": {
        "type": "object",
        "properties": {"status": {"type": "integer"}, "body": {"type": "string"}},
    },
    "opens_handle": False,
    "uses_handle": False,
    "credential": "none",
}]

POLICY_SCHEMA = {
    "type": "object",
    "properties": {"paths": {"type": "array", "items": {"type": "string", "pattern": "^/"}, "minItems": 1}},
    "required": ["paths"],
    "additionalProperties": False,
}

CONNECTION_SCHEMA = {
    "type": ["object", "null"],
    "properties": {"base_url": {"type": "string", "pattern": "^https?://"}},
    "required": ["base_url"],
    "additionalProperties": False,
}

REFERENCE = re.compile(r"(\$+)\{([^}]*)\}")


class Refusal(Exception):
    def __init__(self, code, message, cause="invalid_request"):
        super().__init__(message)
        self.code, self.message, self.cause = code, message, cause


def template(text, fill):
    def swap(m):
        dollars = len(m.group(1))
        kept = "$" * (dollars // 2)
        if dollars % 2 == 0:
            return kept + "{" + m.group(2) + "}"
        return kept + fill
    return REFERENCE.sub(swap, text)


class AsAnswered(urllib.request.HTTPErrorProcessor):
    def http_response(self, request, response):
        return response

    https_response = http_response


OPENER = urllib.request.build_opener(AsAnswered)


def unfit(path):
    if not re.fullmatch(r"/[!-~]*", path):
        return "holds a space, a control character or one outside ASCII; percent-encode it"
    segments = urllib.parse.unquote(path.split("?")[0]).replace("\\", "/").split("/")
    if "." in segments or ".." in segments:
        return "holds a . or .. segment, which leads out of the paths the policy allows"
    return None


class Driver:
    def __init__(self):
        self.paths = []
        self.base_url = None

    def hello(self, params):
        if params.get("protocol") != PROTOCOL:
            raise Refusal(-32602, "the core speaks protocol %d; this driver speaks protocol %d" % (params.get("protocol") or 0, PROTOCOL))
        return {"name": "status", "version": VERSION, "protocol": PROTOCOL, "operations": OPERATIONS,
                "policy_schema": POLICY_SCHEMA, "connection_schema": CONNECTION_SCHEMA}

    def configure(self, params):
        self.paths = params["policy"]["paths"]
        connection = params.get("connection")
        if connection is not None:
            self.base_url = connection["base_url"].rstrip("/")
        return {"entries": [{"key": "paths: " + p, "rule": "STATUS-02", "use": "a GET of a path under " + p} for p in self.paths]}

    def allowed(self, path):
        for prefix in self.paths:
            if path == prefix or path.startswith(prefix.rstrip("/") + "/"):
                return "paths: " + prefix
        return None

    def validate(self, params):
        result = {"problems": [], "refs": []}
        if params["op"] != "get":
            result["problems"].append({"rule": "STATUS-01", "message": "unknown operation %r" % params["op"], "path": "$.do"})
            return result
        args = params.get("args")
        if not isinstance(args, dict) or not isinstance(args.get("path"), str):
            return result
        problem = unfit(template(args["path"], "x"))
        if problem is not None:
            result["problems"].append({"rule": "STATUS-03", "message": "%s %s" % (args["path"], problem), "path": "$.with.path"})
            return result
        key = self.allowed(template(args["path"], "x"))
        if key is None:
            result["problems"].append({"rule": "STATUS-02", "message": "%s is under no entry of policy.paths" % args["path"], "path": "$.with.path"})
            return result
        result["uses"] = [key]
        result["targets"] = ["path" + template(args["path"], "{}")]
        result["exact_targets"] = ["path" + args["path"]]
        return result

    def ready(self, params):
        try:
            OPENER.open(self.base_url + "/", timeout=2).close()
        except (OSError, http.client.HTTPException) as e:
            return {"ready": False, "detail": "%s doesn't answer: %s" % (self.base_url, e), "lasting": False}
        return {"ready": True, "detail": self.base_url + " answers", "lasting": False}

    def prove(self, params):
        return {"proofs": [{"name": "status", "status": "unproven", "detail": "the status driver only sends GET requests and proves nothing more"}]}

    def call(self, params):
        path = params["args"]["path"]
        if params["op"] != "get" or self.allowed(path) is None:
            raise Refusal(1, "%s is under no entry of policy.paths" % path)
        problem = unfit(path)
        if problem is not None:
            raise Refusal(1, "%s %s" % (path, problem))
        url = self.base_url + path
        timeout = max(params.get("deadline_ms", 10000), 1) / 1000
        started = time.monotonic()
        try:
            with OPENER.open(url, timeout=timeout) as response:
                status, body = response.status, response.read(MAX_BODY + 1)
        except http.client.HTTPException as e:
            raise Refusal(1, "GET %s: the answer isn't HTTP that can be read: %r" % (url, e), "unreadable_response")
        except OSError as e:
            late = isinstance(e, TimeoutError) or isinstance(getattr(e, "reason", None), TimeoutError)
            raise Refusal(1, "GET %s: %s" % (url, e), "timeout" if late else "unreachable")
        if len(body) > MAX_BODY:
            raise Refusal(1, "GET %s: the body is over %d bytes" % (url, MAX_BODY), "response_too_large")
        took = int((time.monotonic() - started) * 1000)
        return {"fact": {"status": status, "body": body.decode("utf-8", "replace")},
                "evidence": {"summary": "GET %s: %d" % (path, status), "duration_ms": took}}

    def close(self, params):
        return {}


def answer(message_id, result=None, error=None):
    message = {"jsonrpc": "2.0", "id": message_id}
    if error is None:
        message["result"] = result
    else:
        message["error"] = error
    sys.stdout.write(json.dumps(message) + "\n")
    sys.stdout.flush()


def read_requests(lines):
    for line in sys.stdin:
        lines.put(line)
    os._exit(0)


def main():
    driver = Driver()
    methods = {"hello": driver.hello, "configure": driver.configure, "validate": driver.validate, "ready": driver.ready,
               "prove": driver.prove, "call": driver.call, "close": driver.close}
    lines = queue.Queue()
    threading.Thread(target=read_requests, args=(lines,), daemon=True).start()
    while True:
        line = lines.get()
        if not line.strip():
            continue
        request = json.loads(line)
        method, message_id = request["method"], request["id"]
        if method == "shutdown":
            answer(message_id, {})
            os._exit(0)
        handler = methods.get(method)
        if handler is None:
            answer(message_id, error={"code": -32601, "message": "unknown method %r" % method, "data": {"cause": "invalid_request", "lasting": False}})
            continue
        try:
            answer(message_id, handler(request.get("params") or {}))
        except Refusal as e:
            answer(message_id, error={"code": e.code, "message": e.message, "data": {"cause": e.cause, "lasting": False}})
        except Exception as e:
            print("status driver: %s failed: %r" % (method, e), file=sys.stderr)
            answer(message_id, error={"code": 1, "message": "%s failed: %s" % (method, e), "data": {"cause": "driver_failed", "lasting": False}})


if __name__ == "__main__":
    main()
