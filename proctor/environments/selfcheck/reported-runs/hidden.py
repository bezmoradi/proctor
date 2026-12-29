import json
import os
import pathlib
import re
import shutil
import subprocess
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import forms

tmp, part = pathlib.Path(sys.argv[1]), sys.argv[2]
logs, scratch = pathlib.Path(os.environ["HOME"], ".proctor/logs"), pathlib.Path(os.environ["TMPDIR"])
table = forms.Table()


def fresh():
    for folder in (logs, scratch):
        shutil.rmtree(folder, ignore_errors=True)
    scratch.mkdir()


def proctor(*args, **also):
    done = subprocess.run(["proctor", *args], env={**os.environ, **forms.secrets(), **also}, capture_output=True)
    return done.returncode, done.stdout.decode(), done.stderr.decode()


def held(folder):
    return [path.read_text() for path in sorted(folder.rglob("*")) if path.is_file()]


def received():
    return [text for folder in scratch.glob("proctor-received") for text in held(folder)]


def on(script, form):
    tmp.joinpath("now", script).write_text(form)


def run():
    fresh()
    report = tmp / "run.json"
    code, out, err = proctor("run", "--report", str(report))
    print(f"run: exit {code}")
    said = json.loads(report.read_text())
    if code != 1:
        sys.exit(out + err)
    table.add("terminal", [out])
    table.add("progress on stderr", [err])
    table.add("report and --json", [report.read_text()])
    table.add("run log", held(logs))
    table.add("received transcripts and logs", received())
    counted = sum(len(list(folder.rglob("*.*"))) for folder in scratch.glob("proctor-received"))
    ids = [scenario["id"] for scenario in said["scenarios"]]
    table.add("report show", [proctor("report", "show", *ids, str(report))[1]])
    table.add("run --brief", proctor("run", "--brief", "--log", "off")[1:])
    states = {}
    for scenario in said["scenarios"]:
        kind, form = scenario["id"].split("-")
        states.setdefault((kind, scenario["result"], scenario.get("reason", "-")), []).append(form)
    for (kind, result, reason), found in sorted(states.items()):
        print(kind, result, reason, *(["every form"] if found == forms.numbers() else found))
    print(f"received files: {counted}")


def scripts():
    report = tmp / "run.json"
    ended = {}
    for form in forms.numbers():
        for failing in (["prepare"], ["up", "down"]):
            fresh()
            for script in failing:
                on(script, form)
            code, out, err = proctor("run", "--report", str(report))
            ended.setdefault(f"run, {' and '.join(failing)} failing", set()).add(code)
            table.add(f"{failing[0]} fails: terminal", [out, err], form)
            table.add(f"{failing[0]} fails: log_tail", [report.read_text()], form)
            table.add(f"{failing[0]} fails: run log", held(logs), form)
            for script in failing:
                on(script, "")
    for what, codes in ended.items():
        print(f"{what}: exit", *sorted(codes))


def env():
    ended = {}
    for form in forms.numbers():
        fresh()
        on("up", form)
        code, out, err = proctor("env", "up", "--json")
        ended.setdefault("env up, up failing", set()).add(code)
        table.add("env up", [out, err], form)
        on("up", "")
        fresh()
        proctor("env", "up")
        on("down", form)
        code, out, err = proctor("env", "down")
        ended.setdefault("env down, down failing", set()).add(code)
        table.add("env down", [out, err], form)
        on("down", "")
    for what, codes in ended.items():
        print(f"{what}: exit", *sorted(codes))


def copies():
    fresh()
    for command, *flags in (("mutate", "--keep-going"), ("discover",)):
        report = tmp / f"{command}.json"
        code, out, err = proctor(command, *flags, "--report", str(report))
        print(f"{command}: exit {code}", *re.findall(r"(?m)^Mutants: .*? (killed.*\d)   \(", out))
        table.add(f"{command}: terminal", [out, err])
        table.add(f"{command}: report", [report.read_text()])
        table.add(f"{command}: run log", held(logs))
        fresh()
    code, out, err = proctor("mutants", "html", str(tmp / "mutate.json"), "--out", str(tmp / "pages"))
    print(f"mutants html: exit {code}")
    table.add("mutants html: pages", held(tmp / "pages"))


def rehearsal():
    fresh()
    report = tmp / "run.json"
    code, out, err = proctor("run", "--authoritative", "--rehearse", "--base", "HEAD~1", "--report", str(report))
    print(f"run --authoritative --rehearse: exit {code}")
    table.add("rehearsal: terminal", [out, err])
    table.add("rehearsal: report", [report.read_text()])
    ids = [scenario["id"] for scenario in json.loads(report.read_text())["scenarios"]]
    table.add("rehearsal: report show", [proctor("report", "show", *ids, str(report))[1]])


{"run": run, "rehearsal": rehearsal, "scripts": scripts, "env": env, "copies": copies}[part]()
table.show()
