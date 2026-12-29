import json, os, re, subprocess, sys

want, why, cores, *flags = sys.argv[1:]
want = int(want)
run = subprocess.run(["proctor", "run", "--no-progress", *flags], env=os.environ | {"GOMAXPROCS": cores}, capture_output=True, text=True)
report = flags[flags.index("--report") + 1] if "--brief" in flags else None
document = json.load(open(report)) if report else json.loads(run.stdout)
runs = document["instances"]["runs"]
line = next((x for x in run.stderr.splitlines() if re.match(r"proctor run: \d+ instances?, ", x)), "")
memory = re.escape("since ") + r"([0-9.]+) GB of memory is available, and Proctor counts 1 GB for each instance and leaves 1 GB free"
ROUNDED = 0.05


def says(count, reason):
    return re.fullmatch(rf"proctor run: {count} instances?, {reason}; --instances {count} starts as many again", line)


def fits_memory(count):
    said = says(count, memory)
    if not said:
        return False
    room = float(said[1]) - 1
    return max(1, int(room - ROUNDED)) <= count <= max(1, int(room + ROUNDED))


memory_first = why.startswith("since no more of the instance numbers")
scarce = len(runs) < want and report is not None or (len(runs) < want or len(runs) == want and memory_first) and fits_memory(len(runs))
right = len(runs) == want and (says(want, re.escape(why)) is not None if why else line == "")
order = [name for r in runs for name in r["specifications"]]
if (right or scarce) and run.returncode == 0:
    told = f"{want}, {why}" if why else f"{want}"
    print(f"on {cores}: {told}" + (f", in the order {' '.join(order)}" if want == 1 else ""))
else:
    print(f"on {cores}, {' '.join(flags)}: exit {run.returncode}, {len(runs)} in the report, line: {line}")
