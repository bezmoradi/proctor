#!/bin/sh
. proctor/environments/selfcheck/reported-drivers/lib.sh
repo plurals
mkdir -p "$tmp/work/one" "$tmp/work/two"
printf x >"$tmp/work/one/a.txt"
printf xy >"$tmp/work/two/a.txt"
printf xyz >"$tmp/work/two/b.txt"
cat >proctor/env/up.sh <<S
#!/bin/sh
printf 'environment: reported\ndrivers: { files: { roots: { work: %s } } }\n' "$tmp/work" >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
cat >proctor/proctor.yaml <<'Y'
project: reported-drivers
manifest: manifest.yaml
drivers:
  files: { official: fs, policy: { roots: [work] } }
  tool: { official: cli, policy: { commands: { count: { program: wc, args: [-c], kind: observe } } } }
environment: { up: env/up.sh, down: env/down.sh }
Y
echo 'scenarios:' >proctor/specs/a.yaml
scenario P-1 'counts of one and two' <<'Y'
- { id: one, do: files.tree, with: { root: work, path: one }, expect: { length: { $.entries: 1 } } }
- { id: two, do: files.tree, with: { root: work, path: two }, expect: { length: { $.entries: 2 } } }
- { id: byte, do: files.read, with: { root: work, path: one/a.txt }, expect: { equal: { $.text: x } } }
- { id: bytes, do: files.read, with: { root: work, path: two/a.txt }, expect: { equal: { $.text: xy } } }
- { id: typed, do: tool.run, with: { command: count, stdin: x }, expect: { equal: { $.exit_code: 0 }, matches: { $.stdout_text: "\\s*1\\n" } } }
Y
commit base
export lines=12
say plurals 'lists [0-9]+ [a-z]+|holds [0-9]+ [a-z]+|with [0-9]+ [a-z]+ on stdin|[0-9]+ commands? resolves? to a? ?programs?|RESULT: [A-Z]+' proctor run --no-progress --json
