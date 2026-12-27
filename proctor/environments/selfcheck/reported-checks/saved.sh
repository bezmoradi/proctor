#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/review/lib.sh
repo saved
cat >proctor/proctor.yaml <<'Y'
project: saved
manifest: manifest.yaml
drivers: { cli: { official: cli, policy: { commands: { greet: { program: echo, args: [hello], kind: observe } } } } }
Y
greets() {
	printf 'scenarios:\n  - id: A-1\n    name: a greeting\n    steps: [{ id: greet, do: cli.run, with: { command: greet }, expect: { %s } }]\n' "$1"
}
greets 'equal: { $.exit_code: 0, $.stdout_text: "hello\n" }' >proctor/specs/a.yaml
printf '*.yaml text\n' >.gitattributes
commit base
greets 'equal: { $.exit_code: 0 }' >proctor/specs/a.yaml
lines=2 say still 'assertion_removed|^RESULT: [A-Z]+|changed while .*' proctor diff --base HEAD --working-tree
sed 's/$/\r/' proctor/specs/a.yaml >"$tmp/crlf"
cp "$tmp/crlf" proctor/specs/a.yaml
lines=2 say crlf 'assertion_removed|^RESULT: [A-Z]+|changed while .*' proctor diff --base HEAD --working-tree
real=$(command -v git)
mkdir "$tmp/git"
cat >"$tmp/git/git" <<S
#!/bin/sh
"$real" "\$@"
code=\$?
case " \$* " in
	*' hash-object --stdin-paths '*) "$real" -C "$r" show HEAD:proctor/specs/a.yaml >"$r/proctor/specs/a.yaml" ;;
esac
exit \$code
S
chmod 755 "$tmp/git/git"
PATH=$tmp/git:$PATH lines=2 say 'saved in between' 'assertion_removed|^RESULT: [A-Z]+|proctor diff: .*' proctor diff --base HEAD --working-tree
