import http.client, json, shutil, smtplib, ssl, sys, tempfile

from sims import logged, port, received, running

SECRET = "invented-key-1"
PING = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "ping"})
INITIALIZE = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-06-18"}})
BOTH = {"Accept": "application/json, text/event-stream"}
HANDSHAKE = {"Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13"}
answers = []


def send(at, method, path, headers, body=None):
    link = http.client.HTTPConnection("127.0.0.1", at)
    link.request(method, path, body, headers)
    answer = link.getresponse()
    answers.append(answer.read().decode())
    link.close()
    return answer


def mcp(at):
    session = {"Mcp-Session-Id": send(at, "POST", "/mcp", BOTH, INITIALIZE).getheader("Mcp-Session-Id")}
    send(at, "POST", "/mcp", BOTH | {"Origin": f"http://{SECRET}"}, PING)
    send(at, "POST", "/mcp", {"Accept": SECRET}, PING)
    send(at, "GET", "/mcp", {"Accept": SECRET})
    send(at, "POST", "/mcp", BOTH | session | {"MCP-Protocol-Version": SECRET}, PING)
    send(at, "POST", "/mcp", BOTH | {"Mcp-Session-Id": SECRET}, "[]")


def preflight(path):
    def ask(at):
        asked = {"Origin": "http://127.0.0.1", "Access-Control-Request-Method": "POST"}
        send(at, "OPTIONS", path, asked | {"Origin": f"http://{SECRET}"})
        send(at, "OPTIONS", path, asked | {"Access-Control-Request-Method": SECRET})
        send(at, "OPTIONS", path, asked | {"Access-Control-Request-Headers": SECRET})
        send(at, "GET", path, {"Connection": "Upgrade", "Upgrade": SECRET})

    return ask


def ws(at):
    send(at, "GET", "/a", HANDSHAKE | {"Sec-WebSocket-Key": SECRET})
    send(at, "GET", "/a", HANDSHAKE | {"Sec-WebSocket-Version": SECRET})


def mail(at):
    with smtplib.SMTP("127.0.0.1", at) as s:
        s.starttls(context=ssl._create_unverified_context())
        s.login("bob", "invented-1")
        sent = [f"{name}: {SECRET}@example.com" for name in ("From", "To", "Cc", "Reply-To", "Subject", "Message-ID", "Date")]
        s.sendmail("bob@example.com", ["ann@example.com"], "\r\n".join(sent) + "\r\n\r\nhello\r\n")


def modes(hidden):
    def redact(*names):
        return f"version: 1\nredact: {{ headers: [{', '.join(names) if hidden else 'other'}] }}\n"

    cors = ["origin", "access-control-request-method", "access-control-request-headers", "upgrade"]
    return {
        "mcp": (mcp, redact("origin", "accept", "mcp-protocol-version", "mcp-session-id") + 'servers: [{ id: a, path: /mcp, info: { name: a, version: "1" } }]\n'),
        "http": (preflight("/a"), redact(*cors) + 'cors: { origins: ["http://127.0.0.1"] }\nroutes: [{ id: a, match: { method: POST, path: /a }, respond: { json: {} } }]\n'),
        "oidc": (preflight("/token"), redact(*cors) + 'clients: [{ id: web, redirect_uris: ["http://127.0.0.1/cb"], scopes: [openid] }]\nusers: [{ id: bob }]\n'),
        "ws": (ws, redact("sec-websocket-key", "sec-websocket-version") + "routes: [{ id: a, match: { path: /a } }]\n"),
        "mail": (mail, redact("from", "to", "cc", "reply-to", "subject", "message-id", "date") + "users: [{ name: bob, password_env: SEQ_PASSWORD, addresses: [bob@example.com] }]\n"),
    }


def mailed(config):
    folder, at, reads = tempfile.mkdtemp(dir=sys.argv[1]), port(), port()
    with open(f"{folder}/mail.yaml", "w") as f:
        f.write(config)
    command = [shutil.which("proctor-sim"), "mail", "--smtp", f"127.0.0.1:{at}", "--imap", "", "--imaps", "", "--control", f"127.0.0.1:{reads}", "--tls-name", "127.0.0.1", "--ca-out", f"{folder}/ca.pem", "--file", f"{folder}/mail.yaml"]
    with running(command, folder, "mail", reads):
        mail(at)
        with open(f"{folder}/mail.log") as log:
            yield "mail", received(reads)["entries"], log.read()


for hidden in True, False:
    tried = modes(hidden)
    _, config = tried.pop("mail")
    for each in logged(sys.argv[1], "", tried), mailed(config):
        for mode, entries, printed in each:
            shown = f"{mode}{'' if hidden else ', nothing hidden'}"
            if hidden:
                for entry in entries:
                    if entry.get("refused"):
                        print(f"{shown}: {entry['refused'].split(' (127.')[0]}, {'in a session' if entry['session'] else 'in no session'}")
                for line in printed.splitlines():
                    if "[redacted]" in line and mode != "mcp":
                        print(f"{shown}: {line.split(' ', 4)[4]}")
            print(f"{shown}: the log holds the secret {json.dumps(entries).count(SECRET)} times, the printed messages {printed.count(SECRET)} times, the answers {''.join(answers).count(SECRET)} times")
            answers.clear()
