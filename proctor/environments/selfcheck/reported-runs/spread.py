import json, pathlib, sys

label, code, tmp, scratch = sys.argv[1:]
said = pathlib.Path(tmp, "said").read_text()
report = json.loads(pathlib.Path(tmp, "run.json").read_text())
print(f"{label}: exit {code}")
for error in report.get("errors", []):
    print("  error:", error)
for f in (report.get("report") or {}).get("findings", []):
    print("  finding:", f["rule"], f["message"][:300])
for scenario in report["scenarios"]:
    logs = scenario.get("app_logs", {})
    shown = [logs.get("first_unparsed")] + [line["message"] for line in logs.get("unexpected", [])]
    print(" ", scenario["id"], scenario["result"], scenario.get("reason", "-"), logs.get("secret_lines", 0), "lines:", *[text for text in shown if text])
secrets = report.get("app_log_secrets", {})
print("  the whole log:", secrets.get("result"), secrets.get("lines", 0), *secrets.get("secrets", []))
received = [path for path in pathlib.Path(scratch).rglob("*") if path.is_file() and "proctor-received" in str(path)]
left = sum(text.count("part~") for text in [said, json.dumps(report)] + [path.read_text() for path in received])
print(f"  lines of the secret in the output, the report and {len(received)} received files: {left}")
