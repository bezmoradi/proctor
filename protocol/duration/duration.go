package duration

import (
	"fmt"
	"regexp"
	"time"
)

var pattern = regexp.MustCompile(`^([0-9]+(\.[0-9]+)?(ms|s|m|h))+$`)

func Parse(s string) (time.Duration, error) {
	if !pattern.MatchString(s) {
		return 0, fmt.Errorf("%q isn't a duration with a unit (ms, s, m or h), such as 500ms, 10s or 1h30m", s)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is longer than the longest duration, about 2562047h", s)
	}
	return d, nil
}
