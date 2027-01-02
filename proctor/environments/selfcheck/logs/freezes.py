import os
import signal
import sys

requests, to_driver = os.pipe()
if os.fork():
    os.dup2(requests, 0)
    os.close(requests)
    os.close(to_driver)
    os.execv(sys.argv[1], sys.argv[1:])
signal.signal(signal.SIGQUIT, signal.SIG_IGN)
driver = os.getppid()
nowhere = os.open(os.devnull, os.O_WRONLY)
os.dup2(nowhere, 1)
os.dup2(nowhere, 2)
os.close(requests)
with os.fdopen(to_driver, "w") as out:
    for line in sys.stdin:
        if '"method":"validate"' in line:
            os.kill(driver, signal.SIGSTOP)
        out.write(line)
        out.flush()
