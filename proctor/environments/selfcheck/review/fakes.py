import http.client
import os
import re
import smtplib
import ssl
import subprocess
import sys
import time

SIM, FOLDER = sys.argv[1:]
JSON = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
INITIALIZE = '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}'
running = []


def write(name, text):
    path = os.path.join(FOLDER, name)
    with open(path, "w") as file:
        file.write(text)
    return path


def start(mode, *args):
    log = os.path.join(FOLDER, mode + ".log")
    with open(log, "w") as out:
        running.append(subprocess.Popen([SIM, mode, *args], stdout=out, stderr=out, env={**os.environ, "MPW": "mail-password-1"}))
    for _ in range(100):
        with open(log) as text:
            said = text.read()
        if " version " in said:
            return lambda kind: int(re.search(kind + r"[: ][/]*127\.0\.0\.1:(\d+)", said)[1])
        time.sleep(0.1)
    raise SystemExit(said)


def ask(port, method, path, body=None):
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=3)
    try:
        connection.request(method, path, body, JSON)
        answer = connection.getresponse()
        return f"{answer.status} {answer.read().decode().strip()}".strip()
    except (OSError, http.client.HTTPException) as error:
        return type(error).__name__


def refused(what, route):
    path = write("refused.yaml", "version: 1\nroutes:\n  - id: r\n" + route)
    try:
        ended = subprocess.run([SIM, "http", "--addr", "127.0.0.1:0", "--file", path], capture_output=True, text=True, timeout=1)
        print(f"{what}: exit {ended.returncode}: {ended.stderr.split('refused.yaml: ')[-1].strip()}")
    except subprocess.TimeoutExpired:
        print(f"{what}: accepted")


try:
    refused("date", "    match: { method: GET, path: /r }\n    respond: { json: { day: 2026-01-02 } }\n")
    refused("number", "    match: { method: GET, path: /r }\n    respond: { json: { n: 123456789012345678901 } }\n")
    refused("pattern", '    match: { method: GET, path: /r, query: { q: { matches: "x)|(?:order" } } }\n    respond: { status: 200 }\n')
    port = start("http", "--addr", "127.0.0.1:0", "--file", write("http.yaml", "version: 1\nroutes:\n  - id: big\n    match: { method: POST, path: /big, body: { n: 18446744073709551615 } }\n    respond: { json: { n: 18446744073709551615 } }\n"))("http")
    print("largest number:", ask(port, "POST", "/big", '{"n":18446744073709551615}'))
    print("fault, then a brace:", ask(port, "POST", "/__proctor/faults", '{"route":"big","status":500}}'))
    server = "  - id: %s\n    path: /%s\n    info: { name: s, version: '1' }\n"
    rule = "    on_message: [{ match: { method: initialize }, then: %s }]\n"
    port = start("mcp", "--addr", "127.0.0.1:0", "--file", write("mcp.yaml", "version: 1\nservers:\n" + server % ("plain", "plain") + server % ("closes", "closes") + rule % "[{ close: true }]" + server % ("refuses", "refuses") + rule % "[{ error: { code: -1, message: no } }, { close: true }]"))("http")
    print("close:", ask(port, "POST", "/closes", INITIALIZE))
    print("error, close:", ask(port, "POST", "/refuses", INITIALIZE))
    print("another server:", ask(port, "POST", "/plain", INITIALIZE)[:3])
    print("message, then a brace:", ask(port, "POST", "/plain", INITIALIZE + "}")[:3])
    print("reset:", ask(port, "POST", "/__proctor/reset"))
    authority = os.path.join(FOLDER, "ca.pem")
    port = start("mail", "--smtp", "127.0.0.1:0", "--imaps", "127.0.0.1:0", "--control", "127.0.0.1:0", "--tls-name", "127.0.0.1", "--ca-out", authority, "--file", write("mail.yaml", "version: 1\nusers:\n  - { name: a@example.test, password_env: MPW, addresses: [a@example.test] }\n"))("smtp")
    smtp = smtplib.SMTP("127.0.0.1", port, timeout=3)
    smtp.starttls(context=ssl.create_default_context(cafile=authority))
    smtp.login("a@example.test", "mail-password-1")
    for size in ["SIZE=abc", "SIZE", "SIZE=99999999999999999999999", "SIZE=100"]:
        print(f"{size}: {smtp.mail('a@example.test', [size])[0]}")
        smtp.rset()
    smtp.quit()
finally:
    for sim in running:
        sim.kill()
        sim.wait()
