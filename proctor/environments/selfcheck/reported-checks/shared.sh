#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo shared
work=$tmp/work
cat >proctor/env/up.sh <<Y
#!/bin/sh
mkdir -p "$work" && : >"$work/.keep"
printf 'environment: review\ndrivers: { files: { roots: { work: "$work" } }, cli: { values: { WORK: "$work" } } }\n' >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
Y
cat >proctor/proctor.yaml <<'Y'
project: reported-shared
manifest: manifest.yaml
environment: { up: env/up.sh, down: env/down.sh }
drivers:
  files: { official: fs, policy: { roots: [work] } }
  cli:
    official: cli
    policy:
      commands:
        write: { program: sh, args: [-c, 'echo x >"$WORK/$1"', sh], kind: act, targets: [files], extra_args: 1, env: [WORK] }
        remove: { program: sh, args: [-c, 'rm "$WORK/$1"', sh], kind: act, targets: [files], extra_args: 1, env: [WORK] }
relations:
  - act: { driver: cli, target: files }
    shows:
      - { driver: files, target: root/work }
invariants:
  - id: shared-folder-empty
    do: files.tree
    with: { root: work, exclude: [.keep] }
    expect: { equal: { $.entries: [] } }
Y

scenario() {
	cat <<Y
  - id: $1
    name: writes a file
    steps:
      - { id: write, do: cli.run, with: { command: write, args: ["$1-\${run.id}"] }, expect: { equal: { \$.exit_code: 0 } } }
      - { id: there, do: files.tree, with: { root: work, exclude: [.keep] }, expect: { any: { \$.entries: { path: "$1-\${run.id}" } } } }
Y
}

{
	echo 'scenarios:'
	scenario F-1
	printf '    cleanup:\n      - { id: tidy, do: cli.run, with: { command: remove, args: ["F-1-${run.id}"] }, expect: { equal: { $.exit_code: 0 } } }\n'
	scenario F-2
} >proctor/specs/a.yaml
lines=6 say left '(PASS|FAIL|ERROR) +F-[12]|left_state_behind|got \[\{"[^]]*"path":"F-[0-9]|RESULT: [A-Z]+' proctor run --no-progress
