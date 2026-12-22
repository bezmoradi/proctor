package model

import (
	"fmt"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
)

func ParseDuration(s string) (time.Duration, error) {
	d, err := duration.Parse(s)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("%q must be longer than zero", s)
	}
	return d, nil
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
