#!/bin/sh
tmp=$(mktemp -d) || exit 9
reader=$PWD/proctor/environments/selfcheck/review/reader.py
. proctor/environments/selfcheck/reported-runs/lib.sh
repo said
SAID_KEY=$(printf 'said~key~one~4711\nsaid~key~two~4712\nsaid~key~three~4713')
export SAID_KEY
mkdir -p proctor/drivers/database
sed 's#^CRASH = .*#CRASH = "/"#; /open(DOWN/d; s#^        os._exit(1)#        sys.stderr.write("the key is " + KEY + "\\n")\n        sys.stderr.flush()\n&#' "$reader" >proctor/drivers/database/driver.py
printf '\nKEY = %s\n' "$(python3 -c 'import os; print(repr(os.environ["SAID_KEY"]))')" >"$tmp/key"
sed -i.bak "/^PROTOCOL = /r $tmp/key" proctor/drivers/database/driver.py
rm proctor/drivers/database/driver.py.bak
cat >proctor/proctor.yaml <<'Y'
project: said
manifest: manifest.yaml
secrets: [key]
drivers:
  database: { command: [python3, driver.py], operations: { read: observe }, policy: {} }
environment: { up: env/up.sh, down: env/down.sh }
Y
cat >proctor/env/up.sh <<'U'
#!/bin/sh
printf 'environment: review\nsecrets: { key: { env: SAID_KEY } }\n' >"$PROCTOR_INSTANCE_DIR/binding.yaml"
U
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - { id: A-1, name: one, steps: [{ id: read, do: database.read, with: { what: yes }, expect: { equal: { $.said: yes } } }] }
Y
commit base
proctor run --no-progress --report "$tmp/run.json" >"$tmp/out" 2>&1
echo "exit $?"
grep -o 'its stderr: .*' "$tmp/out"
python3 -I - "$tmp/run.json" <<'P'
import json, sys

report = open(sys.argv[1]).read()
print("the driver's stderr:", json.loads(report)["drivers"][0]["stderr"].strip(), "| parts of the key in the report:", report.count("said~key"))
P
