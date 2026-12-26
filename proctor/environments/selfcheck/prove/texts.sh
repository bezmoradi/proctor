#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project texts
code <<'G'
type part struct {
	Name string
	Any  bool
}

func Same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func Key(parts []part) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = "=" + p.Name
		if p.Any {
			out[i] = "*"
		}
	}
	return out
}
G
rules <<'Y'
  - id: SAME-1
    name: two lists of texts of any length are equal
    function: calc.Same
    ensures: ["!result || every(i, 0, len(a), i < len(b) && a[i] == b[i])"]
    loops: [{ loop: "for i := range a", keeps: ["len(a) == len(b)", "every(k, 0, i, a[k] == b[k])"] }]
  - id: SAME-2
    name: every text equals the first one
    function: calc.Same
    ensures: ["result == (len(a) == len(b) && every(i, 0, len(a), a[i] == b[0]))"]
    loops: [{ loop: "for i := range a", keeps: ["len(a) == len(b)", "every(k, 0, i, a[k] == b[k])"] }]
  - id: KEY-1
    name: texts made in a loop stay as they are in later turns
    function: calc.Key
    requires: ["len(parts) <= 1000"]
    ensures: ["len(result) == len(parts)", 'every(i, 0, len(result), (result[i] == "*") == parts[i].Any)']
    loops: [{ loop: "for i, p := range parts", keeps: ["len(out) == len(parts)", 'every(k, 0, i, (out[k] == "*") == parts[k].Any)'] }]
  - id: KEY-2
    name: a part without a name makes a short text
    function: calc.Key
    requires: ["len(parts) <= 1000"]
    ensures: ['every(i, 0, len(result), result[i] != "=")']
    loops: [{ loop: "for i, p := range parts", keeps: ["len(out) == len(parts)"] }]
Y
prove
