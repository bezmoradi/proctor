#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project fields
code <<'G'
type action struct{ Kind, Command string }

func Kinds(a, b action) bool { return a.Kind == b.Kind }

func Same(a, b action) bool { return a.Kind == b.Kind && a.Command == b.Command }

type call struct{ Kind, Tool, Command string }

func Tools(a, b call) bool { return a.Kind == b.Kind && a.Tool == b.Tool && a.Kind == "command" }

func Slashed(kind, path string) bool {
	found := false
	for i := 0; i < len(path); i++ {
		if path[i] == '/' {
			found = true
		}
	}
	return found && kind == "command"
}
G
rules <<'Y'
  - { id: KINDS-1, name: two commands are the same without a look at their text, function: calc.Kinds, ensures: ['!result || a.Kind != "command" || a.Command == b.Command'] }
  - { id: SAME-1, name: two commands are the same only with the same text, function: calc.Same, ensures: ['!result || a.Kind != "command" || a.Command == b.Command'] }
  - { id: TOOLS-1, name: two commands of one tool are the same without a look at their text, function: calc.Tools, ensures: ['!result || a.Command == b.Command'] }
  - { id: SLASHED-1, name: no command holds a slash, function: calc.Slashed, ensures: ['!result'] }
Y
prove
