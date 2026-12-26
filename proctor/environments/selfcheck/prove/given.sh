#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project given
code <<'G'
type Entry struct {
	Status string
	Path   []string
}

func IsReady(e Entry) bool { return e.Status == "ready" }

func StartsWithRoot(path []string) bool { return len(path) > 0 && path[0] == "root" }

func HasRoot(path []string) bool {
	for _, name := range path {
		if name == "root" {
			return true
		}
	}
	return false
}

func Last(path []string) string { return path[len(path)-1] }
G
rules <<'Y'
  - { id: GIVEN-1, name: a list of texts the function never reads, function: calc.IsReady, ensures: ['result == (e.Status == "ready")'] }
  - { id: GIVEN-2, name: the first text of a list is compared, function: calc.StartsWithRoot, ensures: ['result == (len(path) > 0 && path[0] == "root")'] }
  - { id: GIVEN-3, name: every text of a list is compared, function: calc.HasRoot, requires: ["len(path) <= 2"], ensures: ['result == some(i, 0, len(path), path[i] == "root")'] }
  - { id: GIVEN-4, name: the last text of a list isn't its first, function: calc.Last, requires: ["len(path) > 0"], ensures: ["result == path[0]"] }
Y
prove
