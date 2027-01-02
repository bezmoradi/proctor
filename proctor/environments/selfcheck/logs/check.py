import contextlib
import json
import os
import re
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time

FIXTURES = "proctor/environments/selfcheck/"
NAME = re.compile(r"^\d{8}T\d{6}\.\d{3}Z-(run|prove|mutate|discover)-[0-9a-f]{12}\.jsonl$")
ENV_SECRET = "lg~env~6161"
top = tempfile.mkdtemp()
home = os.path.join(os.path.realpath(top), "home")
logs = os.path.join(home, ".proctor", "logs")
os.mkdir(home)


def env(**more):
    given = {k: v for k, v in os.environ.items() if k not in ("CI", "GITHUB_ACTIONS")}
    return {**given, "HOME": home, "LOGS_API_TOKEN": ENV_SECRET, **more}


def proctor(*args, **more):
    return subprocess.run(["proctor", *args], env=env(**more), capture_output=True, text=True, timeout=100)


def run(only, *args, **more):
    return proctor("run", "-c", FIXTURES + "logs/proctor.yaml", "--no-progress", "--only", only, *args, **more)


def names():
    return sorted(n for n in os.listdir(logs) if NAME.match(n)) if os.path.isdir(logs) else []


def lines(name):
    with open(os.path.join(logs, name)) as f:
        return [json.loads(line) for line in f]


def text(name):
    with open(os.path.join(logs, name)) as f:
        return f.read()


def said(done, command):
    start, _, path = (done.stderr.splitlines() or [""])[-1].partition(" is ")
    return start == f"proctor {command}: the log of this run" and os.path.realpath(path) == os.path.join(logs, names()[-1])


def mode(path):
    return oct(stat.S_IMODE(os.lstat(path).st_mode))


def failed():
    done = run("LONG", "--json")
    answers = [line for line in lines(names()[0]) if line["msg"] == "step answer"]
    print("exit", done.returncode, "logs", len(names()), "named last on stderr", said(done, "run"))
    whole = "".join(f"line {n} of a long answer\n" for n in range(900)) + "the end of it\n"
    print("whole answer", answers[0]["answer"]["stdout_text"] == whole)
    print("names run, instance, scenario, step", [answers[0][k] for k in ("instance", "scenario", "step")], len(answers[0]["run"]))
    report = json.loads(done.stdout)
    print("report", report["result"], "holds the middle", "line 450 of" in done.stdout, "names the log", ".proctor" in done.stdout)
    print("modes", mode(os.path.join(home, ".proctor")), mode(logs), mode(os.path.join(logs, names()[0])))


def passed():
    done = run("SAVED")
    print("exit", done.returncode, "logs", len(names()), "stderr", repr(done.stderr))


def switch():
    for keep, only, more in (("always", "SAVED", {}), ("off", "LONG", {}), ("failed", "LONG", {"CI": "1"}), (None, "LONG", {"CI": "1"})):
        shutil.rmtree(os.path.join(home, ".proctor"), ignore_errors=True)
        done = run(only, *(["--log", keep] if keep else []), **more)
        print(keep, *more, "exit", done.returncode, "logs", len(names()), "named", said(done, "run"), "folder", os.path.exists(os.path.join(home, ".proctor")))
    for args in (["--log", "maybe"], ["--log", "failed", "--authoritative", "--report", os.path.join(top, "r.json")]):
        done = run("LONG", *args)
        print("exit", done.returncode, done.stderr.splitlines()[0])


def commands():
    def on_a_copy(command, config):
        return [FIXTURES + "small-repo.sh", "proctor", command, "-c", f"{FIXTURES}{config}/proctor.yaml", "--no-progress"]

    scripts = {
        "discover": (on_a_copy("discover", "discover-sequence-failures"), "case judged"),
        "mutate": (on_a_copy("mutate", "diffmut-mutate-baseline"), "copy ended"),
        "prove": ([FIXTURES + "logs/prove.sh"], "proof settled"),
    }
    for command, (script, event) in scripts.items():
        done = subprocess.run(["sh", *script], env=env(), capture_output=True, text=True, timeout=100)
        kept = [n for n in names() if f"-{command}-" in n]
        print(command, "exit", done.returncode, "logs", len(kept), "named", said(done, command), "ends", lines(kept[0])[-1]["exit_code"], event, any(line["msg"] == event for line in lines(kept[0])))


def secrets():
    done = run("SHOWN,SAVED", "--log", "always")
    log = text(names()[0])
    answer = [line for line in lines(names()[0]) if line["msg"] == "step answer"][0]
    print("exit", done.returncode, "saved later", "lg~code" in log, "shown as", repr(answer["answer"]["stdout_text"]))
    done = proctor("run", "-c", FIXTURES + "runstate-secrets/proctor.yaml", "--no-progress")
    log = text(names()[-1])
    print("exit", done.returncode, "logs", len(names()), "known values in it", re.findall(r"rs~\w+~47\d\d", log), "readable", len(lines(names()[-1])) > 20)
    done = run("LONG", "--report", os.path.join(top, ENV_SECRET + ".json"))
    print("a variable's value in it", ENV_SECRET in text(names()[-1]), "hidden", "/[redacted].json" in text(names()[-1]), "exit", done.returncode)


def cut():
    def kept(how, only, *args):
        done = proctor("run", "-c", FIXTURES + "logs-cut/proctor.yaml", "--no-progress", "--only", only, *args, LOGS_CUT=how)
        print(how, "exit", done.returncode, "a value saved", "PASS     SAVED-" in done.stdout, "a part of it left", re.findall(r"lg~|~7171", text(names()[-1])))
        return lines(names()[-1])

    for how, instances in (("known", "1"), ("later", "2"), ("lines", "1")):
        output = [line["output"] for line in kept(how, "SAVED-ONE,SAVED-TWO", "--instances", instances) if line["msg"] == "script failed"][0]
        note, _, shown = output.partition("\n")
        print(" ", note, "starts", repr(shown[:20]), "ends", repr(shown[-9:]), "lines", shown.count("\n"))
    answer = [line["answer"] for line in kept("begun", "LONG,SAVED-ONE") if line["msg"] == "step answer"][0]
    print(" ", "ends", repr(answer.partition(" [cut at ")[0][-21:]))


def tail():
    done = proctor("run", "-c", FIXTURES + "logs-cut/proctor.yaml", "--no-progress", "--instances", "1", "--json", LOGS_CUT="tail")
    shown = json.loads(done.stdout)["instances"]["runs"][0]["up"]["log_tail"]
    print("exit", done.returncode, "lines", len(shown), "of", [len(line) for line in shown], "starts", repr(shown[0][:20]))

    for how, count in (("block", 4), ("block", 30), ("passed", 30)):
        key = "\n".join(f"lg~key~{n:02}~{n * 7919:09}" for n in range(count))
        done = proctor("run", "-c", FIXTURES + "logs-cut/proctor.yaml", "--no-progress", "--instances", "1", "--json", LOGS_CUT=how, LOGS_KEY_SECRET=key)
        shown = json.loads(done.stdout)["instances"]["runs"][0]["up"]["log_tail"]
        print("  a key of", count, "lines,", how, "exit", done.returncode, "lines of it left", str(shown).count("lg~key"), "shown", [line[:16] for line in shown])


def unwritable():
    plain = run("LONG", "--log", "off")
    folder = os.path.join(home, ".proctor")
    elsewhere = os.path.join(top, "elsewhere")
    os.mkdir(elsewhere)

    def link():
        os.symlink(elsewhere, folder)

    def file():
        os.remove(folder)
        open(folder, "w").close()

    def locked():
        os.remove(folder)
        os.chmod(home, 0o500)

    for change in (link, file, locked):
        change()
        done = run("LONG")
        fine = run("SAVED")
        same = done.stdout.splitlines()[-1] == plain.stdout.splitlines()[-1]
        print(change.__name__, "exit", done.returncode, "same result", same, "stderr", done.stderr.replace(home, "HOME").splitlines())
        print("  passing: exit", fine.returncode, "stderr", repr(fine.stderr), "written elsewhere", os.listdir(elsewhere))
    os.chmod(home, 0o700)


def slow():
    run_ = subprocess.Popen(["proctor", "run", "-c", FIXTURES + "logs/proctor.yaml", "--no-progress", "--only", "SLOW"], env=env(),
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
    for _ in range(600):
        if run_.poll() is not None:
            break
        kept = names()
        if kept and "scenario started" in text(kept[-1]):
            return run_, kept[-1]
        time.sleep(0.1)
    sys.exit("the slow run never started its scenario")


def stop(run_):
    children = subprocess.run(["ps", "-A", "-o", "pid=,ppid="], capture_output=True, text=True, check=True).stdout.split("\n")
    parents = {int(pid): int(parent) for pid, parent in (c.split() for c in children if c.strip())}
    below = [run_.pid]
    for pid in below:
        below += [child for child, parent in parents.items() if parent == pid]
    for pid in below:
        with contextlib.suppress(ProcessLookupError):
            os.kill(pid, signal.SIGKILL)
    run_.wait()


def old(year, day):
    return f"{year}01{day:02}T000000.000Z-run-{day:012x}.jsonl"


def fill(large):
    for n in large:
        with open(os.path.join(logs, n), "w") as f:
            f.truncate(400 << 20)


def cleaning():
    running, name = slow()
    os.rename(os.path.join(logs, name), os.path.join(logs, old(2019, 1)))
    strangers = ["notes.txt", "20200101T000000.000Z-run-1.jsonl", old(2018, 1) + ".bak", old(2018, 2), old(2018, 3)]
    small = [old(2020 + d // 28, d % 28 + 1) for d in range(60)]
    for n in strangers[:3] + small:
        with open(os.path.join(logs, n), "w") as f:
            f.write("{}\n")
    os.symlink(os.path.join(logs, "notes.txt"), os.path.join(logs, strangers[3]))
    os.mkdir(os.path.join(logs, strangers[4]))
    run("LONG")
    left = [n for n in names() if n not in strangers]
    print("logs", len(left), "small ones all left", set(small) <= set(left))
    for n in small:
        os.remove(os.path.join(logs, n))
    large = [old(2020, d + 1) for d in range(4)]
    fill(large[:3])
    run("LONG")
    print("three of 400 MiB", [n in names() for n in large[:3]], "the running one", old(2019, 1) in names())
    print("strangers left", [n in os.listdir(logs) for n in strangers])
    stop(running)
    fill(large[3:])
    run("LONG")
    print("one more of 400 MiB", [n in names() for n in large], "the ended one", old(2019, 1) in names())


def killed():
    running, name = slow()
    stop(running)
    said_ = [line["msg"] for line in lines(name)]
    print("logs", names() == [name], "from", said_[0], "to", said_[-1])


def commit(project):
    for args in (["init", "-q"], ["add", "-A"], ["-c", "user.name=selfcheck", "-c", "user.email=selfcheck@example.invalid", "commit", "-qm", "all"]):
        subprocess.run(["git", *args], cwd=project, env=env(), check=True)
    return project


def copied(fixture, replaced="", by=""):
    project = os.path.join(top, fixture)
    shutil.copytree(FIXTURES + fixture, os.path.join(project, "proctor"))
    path = os.path.join(project, "proctor", "proctor.yaml")
    with open(path) as config:
        given = config.read()
    if replaced not in given:
        raise SystemExit(f"{path} no longer holds {replaced}")
    with open(path, "w") as config:
        config.write(given.replace(replaced, by))
    return project


def many_steps():
    project = os.path.join(top, "many")
    shutil.copytree(FIXTURES + "logs", os.path.join(project, "proctor"))
    step = "      - { id: s%d, do: cli.run, with: { command: code }, expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: \"code=[^\\n]+\\n\" } } }"
    with open(os.path.join(project, "proctor/specs/logs.yaml"), "w") as specs:
        specs.write("scenarios:\n")
        for part in range(40):
            specs.write(f"  - id: MANY-{part}\n    name: many steps\n    steps:\n" + "\n".join(step % n for n in range(100)) + "\n")
    return commit(project)


def own_programs():
    programs = os.path.join(top, "programs")
    os.mkdir(programs)
    for name in ("proctor", "proctor-driver-cli"):
        shutil.copy2(shutil.which(name), programs)
    shutil.copy2(FIXTURES + "logs/freezes.py", programs)
    return programs


def drivers_of(run_):
    return sorted(map(int, subprocess.run(["pgrep", "-P", str(run_.pid), "-f", "proctor-driver-"], capture_output=True, text=True).stdout.split()))


def silence_for_good(cwd, copies):
    programs = own_programs()
    driver = os.path.join(programs, "proctor-driver-cli")

    def replace(run_):
        while run_.poll() is None and len(drivers_of(run_)) < copies:
            time.sleep(0.005)
        os.link(driver, os.path.join(programs, "real"))
        freezes = os.path.join(programs, "freezes")
        with open(freezes, "w") as script:
            script.write(f"#!/bin/sh\nexec python3 -I '{programs}/freezes.py' '{programs}/real'\n")
        os.chmod(freezes, 0o755)
        os.replace(freezes, driver)

    return freeze(cwd, "driver started", then=replace, PATH=programs + os.pathsep + os.environ["PATH"], GOMAXPROCS=str(copies))


def freeze(cwd, ready, *args, then=None, **more):
    seen = len(names())
    run_ = subprocess.Popen(["proctor", "run", "--no-progress", *args], cwd=cwd, env=env(**more),
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    while run_.poll() is None and not (len(names()) > seen and ready in text(names()[-1])):
        time.sleep(0.005)
    try:
        os.kill(min(drivers_of(run_)), signal.SIGSTOP)
    except (ValueError, ProcessLookupError):
        raise SystemExit("no driver left to freeze: " + run_.communicate(timeout=50)[0])
    if then:
        then(run_)
    return run_.communicate(timeout=50)[0], run_.returncode


STATE = (r"^proctor: the driver didn't answer its \"%s\" request; it was pid \d+ in state T", "SIGQUIT: quit", r"main\.main\(\)")


def frozen():
    said_, code = silence_for_good(many_steps(), 1)
    said_ = [line for line in said_.splitlines() if "scenario MANY-" in line]
    print("exit", code, "lines", len(said_), "the message names the log", "; the log of this run says what it was running and has its goroutine stacks" in said_[0])
    print("further steps counted", "further steps of driver cli couldn't be checked" in said_[0])
    words = [line["stderr"] for line in lines(names()[0]) if line["msg"] == "driver stopped while its steps were checked"]
    print("in the log", len(words), [all(re.search(part.replace("%s", "validate"), word, re.M) for word in words) for part in STATE])


def beside():
    said_, code = silence_for_good(many_steps(), 2)
    said_ = [line for line in said_.splitlines() if "scenario MANY-" in line]
    print("exit", code, "lines", len(said_), "further steps counted", "further step" in said_[0])


def ready():
    project = copied("logs-ready")
    report = os.path.join(top, "report.json")
    said_, code = freeze(commit(project), "waiting for the drivers to be ready", "--report", report)
    with open(report) as file:
        written = json.load(file)
    drivers = written["drivers"]
    print("exit", code, "the message names the report", "; drivers[].stderr in the report says what it was running and has its goroutine stacks" in said_)
    print("in the report", [bool(re.search(part.replace("%s", "ready"), drivers[0]["stderr"], re.M)) for part in STATE])


def silent():
    for at, unreadable, more in (("2", "0", ""), ("0", "2", ""), ("5", "0", INVARIANTS)):
        project = commit(copied("logs-silent", "'2', '0'", f"'{at}', '{unreadable}'"))
        with open(os.path.join(project, "proctor", "proctor.yaml"), "a") as config:
            config.write(more)
        done = subprocess.run(["proctor", "validate"], cwd=project, env=env(), capture_output=True, text=True, timeout=50)
        said_ = [line for line in done.stdout.splitlines() if "driver silent" in line]
        print("exit", done.returncode, "lines", len(said_))
        print("\n".join(line.strip() for line in said_))
        shutil.rmtree(project)


INVARIANTS = """invariants:
  - { id: first, do: silent.read, expect: { equal: { $.said: yes } } }
  - { id: second, do: silent.read, expect: { equal: { $.said: yes } } }
fixtures:
  steps:
    - { id: seed, do: silent.read, expect: { equal: { $.said: yes } } }
"""
cases = {f.__name__: f for f in (failed, passed, switch, commands, secrets, cut, tail, unwritable, cleaning, killed, frozen, beside, ready, silent)}
try:
    cases[sys.argv[1]]()
finally:
    os.chmod(home, 0o700)
    shutil.rmtree(top)
