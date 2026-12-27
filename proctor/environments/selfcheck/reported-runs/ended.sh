#!/bin/sh
tmp=$(mktemp -d) || exit 9
script=$PWD/proctor/environments/selfcheck/reported-runs/ended.py
. proctor/environments/selfcheck/review/lib.sh
repo ended
mkdir -p proctor/drivers/app "$tmp/docker"
cat >proctor/drivers/app/driver.py <<P
import os, time

with open("$tmp/pid.new", "w") as f:
    f.write(str(os.getpid()))
os.rename("$tmp/pid.new", "$tmp/pid")
time.sleep(300)
P
cat >"$tmp/docker/docker" <<D
#!/bin/sh
case "\$1" in
	buildx) echo '{ "manifests": [{ "platform": { "os": "linux", "architecture": "amd64" } }] }' ;;
	run) exec python3 "$r/proctor/drivers/app/driver.py" ;;
esac
D
chmod 755 "$tmp/docker/docker"
cat >proctor/proctor.yaml <<'Y'
project: ended
manifest: manifest.yaml
drivers:
  app: { command: [python3, driver.py], image: "registry.example.invalid/app:1@sha256:0000000000000000000000000000000000000000000000000000000000000000", operations: { read: observe }, policy: {} }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: A-1, name: the application answers, steps: [{ id: read, do: app.read, with: {}, expect: { equal: { $.said: right } } }] }
Y
commit base
ended() { PATH=$tmp/docker:$PATH python3 -I "$script" "$tmp/pid" "$@"; }
for signal in SIGTERM SIGINT; do
	ended "$signal" proctor validate
	ended "$signal" proctor approve A-1
	ended "$signal" proctor drivers pin app
done
