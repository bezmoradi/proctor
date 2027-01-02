import json
import pathlib
import subprocess
import sys

UNSETTLED = '{ method: "${x}", command: "${x}", service: "${x}", name: "${x}", n: %d }'
SAYS = {"act": None, "compute": None, "observe": "reads rather than acts", "by_args": "can't tell from the configuration"}
PREFIX = "proctor-driver-"


def operations(program):
    asked = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "hello", "params": {"protocol": 4, "core_version": "0"}})
    answer = subprocess.run([program], input=asked + "\n", capture_output=True, text=True)
    return json.loads(answer.stdout.splitlines()[0])["result"]["operations"]


def scenarios(number):
    steps = "scenarios:\n"
    for name in kinds:
        steps += f"  - id: {name.replace('.', '-').replace('_', '-').upper()}\n    name: {name}\n    steps:\n"
        steps += f"      - {{ id: s, do: {name}, with: {UNSETTLED % number}, expect: {{ present: [$.x] }} }}\n"
    pathlib.Path("proctor/specs/a.yaml").write_text(steps)


kinds = {}
drivers = []
OFFICIAL = {module.parent.name for module in pathlib.Path(sys.argv[2]).glob("*/go.mod")}
for program in sorted(pathlib.Path(sys.argv[1]).glob(PREFIX + "*")):
    driver = program.name.removeprefix(PREFIX)
    if driver == "golang":
        continue
    drivers.append(driver)
    kinds |= {f"{driver}.{o['name']}": o["kind"] for o in operations(program)}
if missing := OFFICIAL - set(drivers):
    print("not built, so not compared:", *sorted(missing))
config = "project: kinds\nmanifest: manifest.yaml\nenvironment: { up: env/up.sh, down: env/down.sh }\ndrivers:\n"
pathlib.Path("proctor/proctor.yaml").write_text(config + "".join(f"  {d}: {{ official: {d} }}\n" for d in drivers))
scenarios(1)
subprocess.run(["git", "add", "-A"], check=True)
subprocess.run(["git", "-c", "user.name=a", "-c", "user.email=a@example.invalid", "commit", "-qm", "base"], check=True)
scenarios(2)
answer = subprocess.run(["proctor", "diff", "--base", "HEAD", "--working-tree", "--json"], capture_output=True, text=True)
said = {w["scenario"]: w["detail"] for w in json.loads(answer.stdout)["diff"]["weakenings"] if w["kind"] == "observation_changed"}
wrong = 0
for name, kind in kinds.items():
    got = said.get(name.replace(".", "-").replace("_", "-").upper())
    wanted = SAYS[kind]
    if (got is None) != (wanted is None) or wanted and wanted not in got:
        wrong += 1
        print(f"{name}: the driver says {kind}, and diff says {got}")
print(f"diff and the drivers differ about {wrong} operations")
print("every kind was compared:", sorted(set(kinds.values())) == sorted(SAYS))
