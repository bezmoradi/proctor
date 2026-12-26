import os
import smtplib
import ssl
import subprocess

from simulators import FOLDER, SIM, ask, start, stop, write

INITIALIZE = '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}'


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
    stop()
