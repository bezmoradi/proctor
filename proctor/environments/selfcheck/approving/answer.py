import os
import pty
import signal
import subprocess
import sys

QUESTION = b"[y/N] "
answers, command = sys.argv[1].split(","), sys.argv[2:]
signal.alarm(40)
pid, terminal = pty.fork()
if pid == 0:
    os.execvp(command[0], command)
said, asked = b"", 0
while True:
    try:
        more = os.read(terminal, 65536)
    except OSError:
        break
    if not more:
        break
    said += more
    while said.count(QUESTION) > asked:
        answer = answers[asked] if asked < len(answers) else "none"
        asked += 1
        if answer.startswith("!"):
            subprocess.run(["sh", "-c", answer[1:]], check=True)
            answer = "y"
        os.write(terminal, answer.encode() + b"\n")
_, status = os.waitpid(pid, 0)
sys.stdout.write(said.decode().replace("\r\n", "\n"))
print("approve exit", os.waitstatus_to_exitcode(status))
