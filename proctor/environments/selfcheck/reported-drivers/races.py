import http.server
import json
import sys
import threading
import urllib.parse

PORT_FILE, MODE = sys.argv[1], sys.argv[2]
BROKEN = MODE == "broken"
USERS = {"Bearer token-ana-0123456789": "ana", "Bearer token-ben-9876543210": "ben", "Bearer minted-eve-5555555555": "eve"}
COOKIES = {"session=cookie-ana-111111": "ana", "session=cookie-ben-222222": "ben"}
LOCK = threading.RLock()
BOTH_CHECKED = threading.Barrier(2)
ORDERS = {}
TEAMS = {}


def let_the_other_check_too():
    if BROKEN:
        try:
            BOTH_CHECKED.wait(5)
        except threading.BrokenBarrierError:
            BOTH_CHECKED.reset()


class Turn:
    def __enter__(self):
        if not BROKEN:
            LOCK.acquire()

    def __exit__(self, *raised):
        if not BROKEN:
            LOCK.release()


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def reply(self, status, body, cookie=None):
        data = json.dumps(body).encode() if status != 204 else b""
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        if cookie:
            self.send_header("Set-Cookie", cookie)
        self.end_headers()
        self.wfile.write(data)

    def user(self):
        return USERS.get(self.headers.get("Authorization", "")) or COOKIES.get(self.headers.get("Cookie", ""))

    def body(self):
        return json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")

    def do_GET(self):
        kind, name = (self.path.split("/") + [""])[1:3]
        if kind == "orders":
            order = ORDERS.get(urllib.parse.unquote(name))
            self.reply(200 if order else 404, order or {"error": "no such order"})
        elif kind == "teams":
            self.reply(200, TEAMS[name] | {"state": "noted" if TEAMS[name]["notes"] else "empty"})
        elif kind == "me":
            self.reply(200, {"user": self.user(), "sent": [self.headers.get("Authorization"), self.headers.get("Cookie")]})
        else:
            self.reply(200, {"ready": True})

    def do_POST(self):
        sent, parts = self.body(), self.path.split("/")[1:]
        if parts == ["login"]:
            self.reply(200, {"user": sent["user"]}, f"session={'cookie-ana-111111' if sent['user'] == 'ana' else 'cookie-ben-222222'}; Path=/")
        elif parts == ["token"]:
            self.reply(201, {"token": "minted-eve-5555555555"})
        elif parts == ["orders"]:
            ORDERS[sent["id"]] = {"id": sent["id"], "paid": False, "cancelled": False}
            self.reply(201, ORDERS[sent["id"]])
        elif parts == ["teams"]:
            TEAMS[sent["id"]] = {"id": sent["id"], "members": ["ben"], "notes": []}
            self.reply(201, TEAMS[sent["id"]])
        elif parts[0] == "orders":
            self.settle(ORDERS[parts[1]], {"pay": "paid", "cancel": "cancelled"}[parts[2]])
        else:
            self.note(TEAMS[parts[1]], sent["text"])

    def settle(self, order, state):
        with Turn():
            settled = order["paid"] or order["cancelled"]
            let_the_other_check_too()
            if not settled:
                order[state] = True
        self.reply(409 if settled else 200, order)

    def note(self, team, text):
        with Turn():
            member = self.user() in team["members"]
            let_the_other_check_too()
            if member:
                while BROKEN and self.user() in team["members"]:
                    threading.Event().wait(0.01)
                team["notes"].append({"by": self.user(), "text": text})
        self.reply(201 if member else 403, {"text": text})

    def do_DELETE(self):
        parts = self.path.split("/")[1:]
        if len(parts) == 2:
            {"teams": TEAMS, "orders": ORDERS}[parts[0]].pop(parts[1], None)
            self.reply(204, None)
            return
        team, gone = TEAMS[parts[1]], parts[3]
        if self.user() != "ana":
            self.reply(403, {"error": "only ana removes members"})
            return
        with Turn():
            let_the_other_check_too()
            team["notes"] = [n for n in team["notes"] if n["by"] != gone]
            team["members"].remove(gone)
        self.reply(204, None)

    def log_message(self, *args):
        pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
with open(PORT_FILE, "w") as f:
    f.write(str(server.server_port))
server.serve_forever()
