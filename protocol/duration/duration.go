package duration

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const Units = "ms, s, m or h"

var (
	pattern         = regexp.MustCompile(`^([0-9]+(\.[0-9]+)?(ms|s|m|h))+$`)
	unitlessPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
)

func Parse(s string) (time.Duration, error) {
	if !pattern.MatchString(s) {
		if MissesOnlyUnit(s) {
			return 0, fmt.Errorf("%q has no unit; give a duration with a unit (%s), such as %sms or %ss", s, Units, s, s)
		}
		return 0, fmt.Errorf("%q isn't a duration with a unit (%s), such as 500ms, 10s or 1h30m", s, Units)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is longer than the longest duration, about 2562047h", s)
	}
	return d, nil
}

func MissesOnlyUnit(s string) bool {
	if !unitlessPattern.MatchString(s) {
		return false
	}
	ms, err := time.ParseDuration(s + "ms")
	if err != nil || ms <= 0 {
		return false
	}
	_, err = time.ParseDuration(s + "s")
	return err == nil
}

func Format(d time.Duration) string {
	if d < 0 {
		return "-" + formatLength(uint64(-(d+1))+1)
	}
	return formatLength(uint64(d))
}

func formatLength(n uint64) string {
	const (
		millisecond = uint64(time.Millisecond)
		second      = uint64(time.Second)
		minute      = uint64(time.Minute)
		hour        = uint64(time.Hour)
	)
	if n < second {
		return decimal(n/millisecond, n%millisecond, 6) + "ms"
	}
	var b strings.Builder
	if h := n / hour; h > 0 {
		b.WriteString(strconv.FormatUint(h, 10) + "h")
		n %= hour
	}
	if m := n / minute; m > 0 {
		b.WriteString(strconv.FormatUint(m, 10) + "m")
		n %= minute
	}
	if n > 0 {
		b.WriteString(decimal(n/second, n%second, 9) + "s")
	}
	return b.String()
}

func decimal(whole, fraction uint64, digits int) string {
	s := strconv.FormatUint(whole, 10)
	if fraction == 0 {
		return s
	}
	f := strconv.FormatUint(fraction, 10)
	return s + "." + strings.TrimRight(strings.Repeat("0", digits-len(f))+f, "0")
}
