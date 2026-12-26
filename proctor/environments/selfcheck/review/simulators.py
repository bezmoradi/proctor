import http.client
import os
import re
import subprocess
import sys
import time

SIM, FOLDER = sys.argv[1:]
JSON = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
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


def stop():
    for sim in running:
        sim.kill()
        sim.wait()
