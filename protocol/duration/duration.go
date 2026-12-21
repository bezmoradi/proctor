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
	d = d.Round(time.Millisecond)
	if d < time.Second {
		return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
	}
	var b strings.Builder
	if h := d / time.Hour; h > 0 {
		b.WriteString(strconv.FormatInt(int64(h), 10) + "h")
		d -= h * time.Hour
	}
	if m := d / time.Minute; m > 0 {
		b.WriteString(strconv.FormatInt(int64(m), 10) + "m")
		d -= m * time.Minute
	}
	if d > 0 {
		b.WriteString(strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + "s")
	}
	return b.String()
}
