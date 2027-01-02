import collections
import os
import pathlib
import signal
import sys
import threading
import time

from talk import Driver, message

DRIVERS, TIMES = 6, 50
STEP_S, HELD_S = 0.0001, 0.25
root = pathlib.Path(sys.argv[1]).resolve()
(root / "proctor").mkdir()
program = root / "proctor" / "asks"
program.write_text("""#!/usr/bin/perl
vec($asked = "", 0, 1) = 1;
$| = 1;
print select($asked, undef, undef, 0.15) ? "its input ended at once\\n" : "no end of its input in time\\n";
""")
program.chmod(0o755)
CONNECTION = {"repository": {"root": str(root), "protected_root": "proctor", "protected_paths": []}}
seen = collections.Counter()


def hold(pid, after):
    time.sleep(after)
    os.kill(pid, signal.SIGSTOP)
    time.sleep(HELD_S)
    os.kill(pid, signal.SIGCONT)


def ran(driver):
    answer = driver.call("run", {"command": "asks"}, deadline_ms=9000)
    return answer["result"]["fact"]["stdout_text"] if "result" in answer else message(answer) + "\n"


def started(driver):
    opened = driver.call("start", {"command": "asks", "close_stdin": True}, deadline_ms=9000)
    if "error" in opened:
        return message(opened) + "\n"
    handle = opened["result"]["handle"]
    said, until = "", time.monotonic() + 8
    while not said and time.monotonic() < until:
        answer = driver.call("output", {}, handle=handle, deadline_ms=9000)
        said = answer["result"]["fact"]["stdout_text"] if "result" in answer else message(answer) + "\n"
    driver.ask("close", {"handle": handle})
    return said


def ask(how):
    driver = Driver("cli", {"commands": {"asks": {"program": "proctor/asks", "kind": "act", "start": True, "targets": ["input"]}}}, CONNECTION, {})
    for n in range(TIMES):
        holding = threading.Thread(target=hold, args=(driver.program.pid, n * STEP_S))
        holding.start()
        said = how(driver)
        holding.join()
        seen[how.__name__, said] += 1
    driver.end()


threads = [threading.Thread(target=ask, args=(how,)) for how in (ran, started) for _ in range(DRIVERS)]
for thread in threads:
    thread.start()
for thread in threads:
    thread.join()
for (how, text), times in sorted(seen.items()):
    print(f"{times} of {DRIVERS * TIMES} programs {how}: {text}", end="")
