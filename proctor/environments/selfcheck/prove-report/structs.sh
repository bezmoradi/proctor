#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove-report/lib.sh
project structs
code <<'G'
import "errors"

type Account struct {
	Name  string
	spent int64
	open  bool
}

func (a *Account) Charge(amount int64, before error) (left int64, err error) {
	if a == nil || before != nil {
		return 0, errors.New("refused")
	}
	a.spent += amount
	return a.spent, nil
}
G
rules <<'Y'
  - id: THERE
    name: a charge changes nothing
    function: calc.Account.Charge
    requires: ["a != nil", "a.spent == 5", "a.open", "amount == 2", "before == nil"]
    ensures: ["after(a.spent) == a.spent"]
  - id: NONE
    name: a charge without an account passes
    function: calc.Account.Charge
    requires: ["a == nil", "amount == 2", "before != nil"]
    ensures: ["err == nil"]
Y
document
