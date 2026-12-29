import json, os, re, subprocess, sys

want, why, cores, *flags = sys.argv[1:]
want = int(want)
brief = "--brief" in flags


def chosen(flags):
    run = subprocess.run(["proctor", "run", "--no-progress", *flags], env=os.environ | {"GOMAXPROCS": cores}, capture_output=True, text=True)
    document = json.load(open(flags[flags.index("--report") + 1])) if "--brief" in flags else json.loads(run.stdout)
    line = next((x for x in run.stderr.splitlines() if re.match(r"proctor run: \d+ instances?, ", x)), "")
    return run, document["instances"]["runs"], line


run, runs, line = chosen(flags)
memory = re.escape("since ") + r"([0-9.]+) GB of memory is available, and Proctor counts 1 GB for each instance and leaves 1 GB free"
ROUNDED = 0.05


def says(count, reason, line):
    return re.fullmatch(rf"proctor run: {count} instances?, {reason}; --instances {count} starts as many again", line)


def fits_memory(count, line):
    said = says(count, memory, line)
    if not said:
        return False
    room = float(said[1]) - 1
    return max(1, int(room - ROUNDED)) <= count <= max(1, int(room + ROUNDED))


memory_first = why.startswith("since no more of the instance numbers")
right = len(runs) == want and (says(want, re.escape(why), line) is not None if why else line == "")
if brief:
    scarce = False
    if len(runs) < want and line == "":
        _, told_runs, told_line = chosen(["--json"])
        scarce = len(told_runs) == len(runs) and fits_memory(len(told_runs), told_line)
else:
    scarce = (len(runs) < want or len(runs) == want and memory_first) and fits_memory(len(runs), line)
order = [name for r in runs for name in r["specifications"]]
if (right or scarce) and run.returncode == 0:
    told = f"{want}, {why}" if why else f"{want}"
    print(f"on {cores}: {told}" + (f", in the order {' '.join(order)}" if want == 1 else ""))
else:
    print(f"on {cores}, {' '.join(flags)}: exit {run.returncode}, {len(runs)} in the report, line: {line}")
