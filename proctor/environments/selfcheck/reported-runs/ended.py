import contextlib, os, pty, signal, subprocess, sys, time

pids, how, *command = sys.argv[1:]


def alive(pid):
    state = subprocess.run(["ps", "-o", "stat=", "-p", pid], capture_output=True, text=True).stdout
    return state.strip() not in ("", "Z")


if os.path.exists(pids):
    os.remove(pids)
ours, theirs = pty.openpty()
run = subprocess.Popen(command, stdin=theirs, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
until = time.monotonic() + 30
while not os.path.exists(pids) and run.poll() is None and time.monotonic() < until:
    time.sleep(0.05)
started = os.path.exists(pids)
run.send_signal(getattr(signal, how))
try:
    said = run.communicate(timeout=15)[0]
except subprocess.TimeoutExpired:
    said = "it went on for 15 seconds"
    run.kill()
driver = open(pids).read().strip() if started else ""
until = time.monotonic() + 5
while started and alive(driver) and time.monotonic() < until:
    time.sleep(0.05)
left = started and alive(driver)
if left:
    with contextlib.suppress(ProcessLookupError):
        os.kill(int(driver), signal.SIGKILL)
state = "still runs" if left else "ended" if started else "never started"
print(f"{' '.join(command)}, {how}: exit {run.returncode}, its driver {state}")
if left or not started:
    print(said)
