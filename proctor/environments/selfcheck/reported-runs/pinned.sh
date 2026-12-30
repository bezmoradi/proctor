#!/bin/sh
tmp=$(mktemp -d) || exit 9
script=$PWD/proctor/environments/selfcheck/reported-runs/pinned.py
. proctor/environments/selfcheck/review/lib.sh
repo pinned
mkdir -p proctor/drivers/app "$tmp/docker"
echo 'print()' >proctor/drivers/app/driver.py
printf '#!/bin/sh\necho $$ >"%s"\nexec sleep 300\n' "$tmp/pid" >"$tmp/docker/docker"
chmod +x "$tmp/docker/docker"
cat >proctor/proctor.yaml <<'Y'
project: pinned
manifest: manifest.yaml
drivers:
  app: { command: [python3, driver.py], image: "registry.example.invalid/app:1", operations: { read: observe }, policy: {} }
Y
for signal in SIGTERM SIGINT; do
	PATH=$tmp/docker:$PATH python3 -I "$script" "$tmp/pid" "$signal"
done
