package exact

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

func Problem(text string, read float64) string {
	if math.IsNaN(read) || math.IsInf(read, 0) {
		return ""
	}
	digits := strings.ReplaceAll(text, "_", "")
	mantissa, _, _ := strings.Cut(strings.ToLower(digits), "e")
	same := read == 0 && !strings.ContainsAny(mantissa, "123456789")
	if read != 0 {
		written, ok := new(big.Rat).SetString(digits)
		held, _ := new(big.Rat).SetString(strconv.FormatFloat(read, 'g', -1, 64))
		same = !ok || written.Cmp(held) == 0
	}
	if same {
		return ""
	}
	return fmt.Sprintf("the number %s can't be held exactly and would be read as %s; give a whole number up to 18446744073709551615 or a number of at most 15 digits, or quote it where text is meant", text, strconv.FormatFloat(read, 'g', -1, 64))
}
