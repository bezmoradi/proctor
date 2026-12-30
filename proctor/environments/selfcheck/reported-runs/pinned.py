import os, signal, subprocess, sys, time

started, how = sys.argv[1:]
if os.path.exists(started):
    os.remove(started)
signal.signal(signal.SIGINT, signal.SIG_DFL)
run = subprocess.Popen(["proctor", "drivers", "pin", "app"], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
until = time.monotonic() + 30
while not os.path.exists(started) and run.poll() is None and time.monotonic() < until:
    time.sleep(0.02)
reading = os.path.exists(started) and run.poll() is None
run.send_signal(getattr(signal, how))
try:
    said = run.communicate(timeout=15)[0]
except subprocess.TimeoutExpired:
    run.kill()
    said = "it went on for 15 seconds\n"
print(f"{how} while docker {'reads the tag' if reading else 'never started'}: exit {run.returncode}: {said}", end="")
