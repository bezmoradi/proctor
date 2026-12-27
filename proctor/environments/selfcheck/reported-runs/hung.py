import os, signal, subprocess, sys, time

started, hangs, how, *command = sys.argv[1:]
run = subprocess.Popen(command, env={**os.environ, "HANGS": hangs, "HUNG": started}, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, start_new_session=True)
while run.poll() is None and not (os.path.exists(started) and os.path.getsize(started)):
    time.sleep(0.02)
waited = run.poll() is None
run.send_signal(getattr(signal, how))
try:
    said = run.communicate(timeout=40)[0]
    ended = "ended"
except subprocess.TimeoutExpired:
    ended, said = "went on", ""
left = "ended"
if waited:
    try:
        os.kill(int(open(started).read()), signal.SIGKILL)
        left = "still ran"
    except ProcessLookupError:
        pass
if ended != "ended":
    said = run.communicate()[0]
print(f"{' '.join(command[1:])}, {how} while git {hangs} hangs: {'waited' if waited else 'never waited'}, {ended}, git {left}, exit {run.returncode if ended == 'ended' else 'none'}")
for line in said.splitlines():
    if "after the interrupt" in line or "RESULT" in line or '"result"' in line:
        print("  " + line.strip())
