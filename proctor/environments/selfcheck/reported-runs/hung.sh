#!/bin/sh
tmp=$(mktemp -d) || exit 9
script=$PWD/proctor/environments/selfcheck/reported-runs/hung.py
. proctor/environments/selfcheck/review/lib.sh
repo hung
cat >proctor/proctor.yaml <<'Y'
project: hung
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers: { cli: { official: cli, policy: { commands: { answer: { program: sh, args: [-c, echo answer], file_args: [], kind: observe } } } } }
Y
cat >proctor/specs/a.yaml <<'Y'
scenarios:
  - id: A-1
    name: the answer
    steps: [{ id: read, do: cli.run, with: { command: answer }, expect: { equal: { $.exit_code: 0, $.stdout_text: "answer\n" } } }]
Y
commit base
git=$(command -v git)
mkdir "$tmp/hangs" "$tmp/out"
cat >"$tmp/hangs/git" <<S
#!/bin/sh
for arg; do
	if [ "\$arg" = "\$HANGS" ]; then
		echo \$\$ >"\$HUNG"
		exec sleep 600
	fi
done
exec "$git" "\$@"
S
chmod +x "$tmp/hangs/git"
PATH=$tmp/hangs:$PATH
say healthy '^RESULT: [A-Z]+' proctor run --no-progress
cases=0
hung() {
	cases=$((cases + 1))
	python3 -I "$script" "$tmp/case-$cases" "$@" >"$tmp/case-$cases.out" 2>&1 &
}
hung status SIGTERM proctor run --no-progress
hung status SIGINT proctor run --no-progress
hung ls-files SIGTERM proctor run --no-progress
hung status SIGTERM proctor prove --json
hung "$tmp/out" SIGTERM proctor run --no-progress --report ../out/report.json
hung "$tmp/out" SIGINT proctor mutate --report ../out/report.json
wait
n=0
while [ "$n" -lt "$cases" ]; do
	n=$((n + 1))
	sed "s#$tmp#TMP#g" "$tmp/case-$n.out"
done
