import json
import subprocess

driver = subprocess.Popen(["proctor-driver-totp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)


def ask(method, params):
    driver.stdin.write(json.dumps({"jsonrpc": "2.0", "id": 1, "method": method, "params": params}) + "\n")
    driver.stdin.flush()
    return json.loads(driver.stdout.readline())


ask("hello", {"protocol": 3, "core_version": "0"})
configured = ask("configure", {"policy": None, "connection": None, "secrets": {}})
print("configure:", "refused" if "error" in configured else "accepted")
for method, params in [("ready", {}), ("prove", {}), ("call", {"op": "code", "args": {}})]:
    error = ask(method, params)["error"]
    print(method + ":", error["data"]["cause"], error["message"])
driver.stdin.close()
print("exit", driver.wait())
