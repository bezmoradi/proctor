import os
import pty
import subprocess
import sys

reader, writer = os.pipe()
os.close(reader)
typed, stdin = pty.openpty()
os.write(typed, b"y\ny\n")
command = subprocess.Popen(sys.argv[1:], stdin=stdin, stdout=writer, stderr=subprocess.PIPE, text=True)
said = command.communicate(timeout=30)[1]
print(f"exit {command.returncode}")
for line in said.splitlines():
    print(f"  {line}")
