#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project own-name
code <<'G'
type Inner struct{ X int8 }

type S struct {
	S Inner
	X int8
}

type T struct{ S }

func Items(o []T) bool { return len(o) == 1 && o[0].S.X == 1 && o[0].S.S.X == 0 }

func Param(o T) bool { return o.S.X == 1 && o.S.S.X == 0 }

func Set(o *T) { o.S.S.X = 1 }
G
rules <<'Y'
  - { id: ITEMS-1, name: the outer field is 0, function: calc.Items, ensures: ["!result || o[0].S.X == 0"] }
  - { id: ITEMS-2, name: the outer field is 1, function: calc.Items, ensures: ["!result || o[0].S.X == 1"] }
  - { id: PARAM-1, name: the outer field is 0, function: calc.Param, ensures: ["!result || o.S.X == 0"] }
  - { id: PARAM-2, name: the outer field is 1, function: calc.Param, ensures: ["!result || o.S.X == 1"] }
  - { id: SET-1, name: the outer field is set, function: calc.Set, requires: ["o != nil"], ensures: ["after(o.S.X) == 1"] }
  - { id: SET-2, name: the inner field is set, function: calc.Set, requires: ["o != nil"], ensures: ["after(o.S.S.X) == 1"] }
Y
prove
