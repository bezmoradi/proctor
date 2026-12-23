import http.client
import json
import os
import socket
import threading
import urllib.error
import urllib.parse
import urllib.request
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

USERINFO = os.environ["OIDC_ISSUER"].rstrip("/") + "/userinfo"
DATABASE = urllib.parse.urlsplit(os.environ["DATABASE_URL"])
notes = {}
lock = threading.Lock()


class ProviderFailed(Exception):
    pass


def subject(header):
    if not header.startswith("Bearer "):
        return None
    request = urllib.request.Request(USERINFO, headers={"Authorization": header})
    try:
        with urllib.request.urlopen(request, timeout=5) as response:
            claims = json.load(response)
    except urllib.error.HTTPError as refusal:
        if refusal.code in (401, 403):
            return None
        raise ProviderFailed from refusal
    except (OSError, ValueError, http.client.HTTPException) as failure:
        raise ProviderFailed from failure
    if not isinstance(claims, dict) or not isinstance(claims.get("sub"), str) or not claims["sub"]:
        raise ProviderFailed
    return claims["sub"]


def database_answers():
    try:
        with socket.create_connection((DATABASE.hostname, DATABASE.port or 5432), timeout=2):
            return True
    except OSError:
        return False


class Handler(BaseHTTPRequestHandler):
    def send(self, status, body):
        data = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def user(self):
        try:
            user = subject(self.headers.get("Authorization", ""))
        except ProviderFailed:
            self.send(503, {"error": "identity provider unavailable"})
            return None
        if user is None:
            self.send(401, {"error": "unauthorized"})
        return user

    def do_GET(self):
        if self.path == "/healthz":
            if database_answers():
                self.send(200, {"status": "ok"})
            else:
                self.send(503, {"status": "database unreachable"})
            return
        user = self.user()
        if user is None:
            return
        if self.path == "/api/me":
            self.send(200, {"user_id": user})
        elif self.path.startswith("/api/notes/"):
            with lock:
                note = notes.get(self.path[len("/api/notes/"):])
            if note is None or note["owner"] != user:
                self.send(404, {"error": "not_found"})
            else:
                self.send(200, note)
        else:
            self.send(404, {"error": "not_found"})

    def do_POST(self):
        user = self.user()
        if user is None:
            return
        if self.path != "/api/notes":
            self.send(404, {"error": "not_found"})
            return
        try:
            body = json.loads(self.rfile.read(max(0, int(self.headers.get("Content-Length", "0")))))
            text = body["text"]
        except (ValueError, KeyError, TypeError):
            self.send(400, {"error": "text is required"})
            return
        if not isinstance(text, str) or not text:
            self.send(400, {"error": "text is required"})
            return
        note = {"id": str(uuid.uuid4()), "owner": user, "text": text}
        with lock:
            notes[note["id"]] = note
        self.send(201, note)


ThreadingHTTPServer(("0.0.0.0", 8080), Handler).serve_forever()
