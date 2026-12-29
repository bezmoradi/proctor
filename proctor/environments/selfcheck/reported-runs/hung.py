import os, signal, subprocess, sys, time

started, hangs, how, *command = sys.argv[1:]
signal.signal(signal.SIGINT, signal.SIG_DFL)
run = subprocess.Popen(command, env={**os.environ, "HANGS": hangs, "HUNG": started}, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, start_new_session=True)
until = time.monotonic() + 30


def reached():
    return os.path.exists(started) and os.path.getsize(started) > 0


while run.poll() is None and not reached() and time.monotonic() < until:
    time.sleep(0.02)
waited = run.poll() is None and reached()
run.send_signal(getattr(signal, how))
try:
    said = run.communicate(timeout=40)[0]
    ended = "ended"
except subprocess.TimeoutExpired:
    ended, said = "went on", ""
left = "ended"
if waited:
    git = int(open(started).read())
    until = time.monotonic() + 5
    try:
        while time.monotonic() < until:
            os.kill(git, 0)
            time.sleep(0.02)
        os.kill(git, signal.SIGKILL)
        left = "still ran"
    except ProcessLookupError:
        pass
if ended != "ended":
    try:
        os.killpg(run.pid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    said = run.communicate()[0]
print(f"{' '.join(command[1:])}, {how} while git {hangs} {'is slow' if 'SLOW' in os.environ else 'hangs'}: {'waited' if waited else 'never waited'}, {ended}, git {left}, exit {run.returncode if ended == 'ended' else 'none'}")
for line in said.splitlines():
    if "interrupt" in line or "RESULT" in line or '"result"' in line:
        print("  " + line.strip())
