package number

import (
	"encoding/json"
	"math/big"
	"strings"
)

type decimal struct {
	negative bool
	digits   string
	exponent *big.Int
}

func Equal(a, b json.Number) bool {
	x, okX := read(a.String())
	y, okY := read(b.String())
	if !okX || !okY || x.digits != y.digits {
		return false
	}
	return x.digits == "" || x.negative == y.negative && x.exponent.Cmp(y.exponent) == 0
}

func Key(n json.Number) (string, bool) {
	d, ok := read(n.String())
	switch {
	case !ok:
		return "", false
	case d.digits == "":
		return "0", true
	case d.negative:
		return "-" + d.digits + "e" + d.exponent.String(), true
	}
	return d.digits + "e" + d.exponent.String(), true
}

func read(text string) (decimal, bool) {
	unsigned, negative := strings.CutPrefix(text, "-")
	mantissa, power, hasPower := strings.Cut(strings.ToLower(unsigned), "e")
	exponent := new(big.Int)
	if hasPower {
		if _, ok := exponent.SetString(power, 10); !ok {
			return decimal{}, false
		}
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := whole + fraction
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return decimal{}, false
	}
	exponent.Sub(exponent, big.NewInt(int64(len(fraction))))
	digits = strings.TrimLeft(digits, "0")
	short := strings.TrimRight(digits, "0")
	exponent.Add(exponent, big.NewInt(int64(len(digits)-len(short))))
	return decimal{negative: negative, digits: short, exponent: exponent}, true
}
