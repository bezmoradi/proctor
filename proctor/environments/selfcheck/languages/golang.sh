#!/bin/sh
part=${part-values}
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project form
mkdir -p proctor/drivers/golang
reader=$(dirname "$(command -v proctor)")/proctor-driver-golang
if [ ! -f "$reader" ]; then
	echo "$reader is missing; build proctor with scripts/build.sh, which builds it too"
	exit 9
fi
cp "$reader" proctor/drivers/golang/reader || exit 9
sed -i.old '/^drivers:/a\
  golang: { command: [./reader], operations: { translate: observe, run: observe } }
' proctor/proctor.yaml
rm proctor/proctor.yaml.old
code <<'G'
import (
	"errors"
	"fmt"
)

type Item struct {
	Name  string
	Price int64
}

type Order struct {
	Paid  bool
	Total int64
	Items []Item
}

type Account struct{ Spent, Limit int64 }

func (a *Account) Charge(n int64) (err error) {
	if a == nil {
		return errors.New("no account")
	}
	if n < 0 || n > a.Limit-a.Spent {
		return fmt.Errorf("can't charge %d", n)
	}
	a.Spent += n
	return nil
}

func Spent(a *Account) int64 { return a.Spent }

func Pay(o Order, n int64) Order {
	o.Paid = n >= o.Total && o.Total > 0
	o.Total -= n
	return o
}

func Named(items []Item, name string) int {
	for i := range items {
		if items[i].Name == name {
			return i
		}
	}
	return -1
}

func Double(list []int32) {
	for i, v := range list {
		list[i] = v * 2
	}
}

func Without(list []int64, x int64) []int64 {
	var out []int64
	for _, v := range list {
		if v != x {
			out = append(out, v)
		}
	}
	return out
}

func More(list []int64, v int64) []int64 { return append(list, v, v+1) }

func Share(a, b int32, n int) int32 {
	if b == 0 || n < 0 {
		return 0
	}
	return a/b + a%b + a<<n - a>>uint(n)
}

func Steep(a int32, n int) int32 { return a >> n }

func Stop(text string, i int) byte {
	if i < 0 {
		panic("below")
	}
	return text[i]
}

func Halves(n uint8) int {
	turns := 0
	for ; n > 0; n /= 2 {
		turns++
	}
	return turns
}

func Real(a float64) float64 { return a }

type Rule struct{ Words []string }

func Covers(rules []Rule, word string) bool {
	for _, r := range rules {
		if len(r.Words) > 0 && r.Words[0] == word {
			return true
		}
	}
	return false
}

func Wipe(rules []Rule) {
	if len(rules) > 0 && len(rules[0].Words) > 0 {
		rules[0].Words[0] = ""
	}
}

type Shelf struct{ Size }

type Size struct{ Wide, High int8 }

func Fits(s []Shelf) bool { return len(s) == 2 && s[0].Size == s[1].Size }

type Room struct {
	Size  int64
	Price float64
}

func Rooms(r []Room) bool { return len(r) == 2 && r[0].Size == r[1].Size }

func Late(a int) int {
	defer func() {}()
	return a
}
G
if [ "$part" = lists ]; then
	rules <<'Y'
  - { id: CHARGE-1, name: n, function: calc.Account.Charge, requires: ["a != nil", "a.Spent >= 0", "a.Limit >= a.Spent"], ensures: ["err != nil || after(a.Spent) == a.Spent + n", "after(a.Spent) <= a.Limit"] }
  - { id: NAMED-1, name: n, function: calc.Named, requires: ["len(items) <= 2"], ensures: ["result < 1"] }
  - { id: DOUBLE-1, name: n, function: calc.Double, requires: ["every(k, 0, len(list), list[k] < 1000 && list[k] > -1000)"], ensures: ["every(k, 0, len(list), after(list)[k] == 2 * list[k])"], loops: [{ loop: "for i, v := range list", keeps: ["every(k, 0, i, list[k] == 2 * before(list)[k])", "every(k, i, len(list), list[k] == before(list)[k])"] }] }
  - { id: WITHOUT-1, name: n, function: calc.Without, ensures: ["every(k, 0, len(result), result[k] != x)"], loops: [{ loop: "for _, v := range list", keeps: ["every(k, 0, len(out), out[k] != x)", "len(out) <= turns"] }] }
  - { id: MORE-1, name: n, function: calc.More, ensures: ["len(result) == len(list) + 2", "result[len(list)] == v"] }
  - { id: MORE-2, name: n, function: calc.More, ensures: ["result[len(list) + 1] > v"] }
  - { id: COVERS-1, name: n, function: calc.Covers, ensures: ["len(rules) > 0 || !result"] }
  - { id: WIPE-1, name: n, function: calc.Wipe, ensures: ["len(rules) < 2 || len(rules[1].Words) == 0 || after(rules)[1].Words[0] == rules[1].Words[0]"] }
  - { id: FITS-1, name: n, function: calc.Fits, ensures: ["len(s) != 2 || result == (s[0] == s[1])"] }
  - { id: ROOMS-1, name: n, function: calc.Rooms, ensures: ["!result || r[0] == r[1]"] }
Y
else
	rules <<'Y'
  - { id: CHARGE-2, name: n, function: calc.Account.Charge, ensures: ["err == nil"] }
  - { id: SPENT-1, name: n, function: calc.Spent, ensures: ["result == a.Spent"] }
  - { id: PAY-2, name: n, function: calc.Pay, requires: ["n > 0"], ensures: ["result.Total < o.Total"] }
  - { id: NAMED-2, name: n, function: calc.Named, ensures: ["result == -1 || len(items[result].Name) == len(name)"], loops: [{ loop: "for i := range items", keeps: ["i >= 0"] }] }
  - { id: SHARE-1, name: n, function: calc.Share, requires: ["n == 0"], ensures: ["b != 0 || result == 0", "b != 1 || result == a"] }
  - { id: STEEP-1, name: n, function: calc.Steep, requires: ["a >= 0"], ensures: ["result <= a"] }
  - { id: STOP-2, name: n, function: calc.Stop, requires: ["i < len(text)"], ensures: ["result == text[i]"] }
  - { id: HALVES-1, name: n, function: calc.Halves, ensures: ["result <= 8"] }
  - { id: REAL-1, name: n, function: calc.Real, ensures: ["true"] }
  - { id: LATE-1, name: n, function: calc.Late, ensures: ["result == a"] }
  - { id: GONE-1, name: n, function: calc.Gone, ensures: ["result == a"] }
Y
fi
prove | grep -v '^int and uint' >"$tmp/said-go"
sed -i.old 's/function: calc\./function: golang:calc./' proctor/proofs/rules.yaml
rm proctor/proofs/rules.yaml.old
prove | sed 's/driver golang: translate failed: //; s/driver golang finds no function calc.[A-Za-z]*: //; /^  assumes: /d' >"$tmp/said-form"
sed 's/the compiled function/the running function/' "$tmp/said-go" >"$tmp/said-go-named"
cat "$tmp/said-go"
diff "$tmp/said-go-named" "$tmp/said-form" && echo "the same through the form"
