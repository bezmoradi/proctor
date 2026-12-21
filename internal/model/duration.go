package model

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const DurationUnits = "ms, s, m or h"

var (
	durationPattern = regexp.MustCompile(`^([0-9]+(\.[0-9]+)?(ms|s|m|h))+$`)
	unitlessPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
)

func ParseDuration(s string) (time.Duration, error) {
	if !durationPattern.MatchString(s) {
		if missesOnlyUnit(s) {
			return 0, fmt.Errorf("%q has no unit; give a duration with a unit (%s), such as %sms or %ss", s, DurationUnits, s, s)
		}
		return 0, fmt.Errorf("%q isn't a duration with a unit (%s), such as 500ms, 10s or 1h30m", s, DurationUnits)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is longer than the longest duration, about 2562047h", s)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%q must be longer than zero", s)
	}
	return d, nil
}

func missesOnlyUnit(s string) bool {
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

func FormatDuration(d time.Duration) string {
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

func (s Step) Durations() []string {
	out := []string{s.Timeout, s.Wait}
	if s.Eventually != nil {
		out = append(out, s.Eventually.Within, s.Eventually.Every)
	}
	for _, w := range []*Window{s.Consistently, s.Never} {
		if w != nil {
			out = append(out, w.For, w.Every)
		}
	}
	if s.Repeat != nil {
		out = append(out, s.Repeat.Every)
	}
	if s.Retry != nil {
		out = append(out, s.Retry.Within, s.Retry.Every)
	}
	return out
}

func (c *Config) Durations() []string {
	var out []string
	if c.TimeLimits != nil {
		out = append(out, c.TimeLimits.MaxWindow, c.TimeLimits.MaxCall)
	}
	if c.AppLogs != nil {
		out = append(out, c.AppLogs.FlushWait)
	}
	if c.Fixtures != nil && c.Fixtures.Refresh != nil {
		out = append(out, c.Fixtures.Refresh.BeforeExpiry)
	}
	return out
}
