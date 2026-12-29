import fcntl, glob, os, signal, subprocess, sys, time

folder, name, how, *command = sys.argv[1:]
path = os.path.join(folder, name)


def opened(pid):
    if os.path.isdir("/proc/self/fd"):
        try:
            return any(os.path.realpath(fd) == path for fd in glob.glob(f"/proc/{pid}/fd/*"))
        except OSError:
            return False
    listed = subprocess.run(["lsof", "-a", "-p", str(pid), "-Fn", "--", path], capture_output=True, text=True)
    return "\nn" + path in listed.stdout


with open(path, "a") as lock:
    fcntl.flock(lock, fcntl.LOCK_EX)
    run = subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    for tries in range(200):
        if run.poll() is not None or opened(run.pid):
            break
        time.sleep(0.05)
    waited = run.poll() is None
    run.send_signal(getattr(signal, how))
    try:
        run.wait(15)
        ended = "ended"
    except subprocess.TimeoutExpired:
        ended = "went on"
said = run.communicate()[0]
print(f"{' '.join(command[:3])}, {name}, {how}: {'waited' if waited else 'never waited'}, {ended}, exit {run.returncode}")
if not waited or ended != "ended":
    print(said)
