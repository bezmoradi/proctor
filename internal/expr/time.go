package expr

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	TimePrefix = "time."
	TimeKey    = "time."
)

const maxTimeOffset = 36600 * 24 * time.Hour

const (
	FormatRFC3339   = "rfc3339"
	FormatRFC3339MS = "rfc3339_ms"
	FormatEpoch     = "epoch"
	FormatEpochMS   = "epoch_ms"
	FormatDate      = "date"
)

var timeRE = regexp.MustCompile(`^time\.([a-z_]+)(?:([+-])([0-9]+)([a-z]+))?(?::([a-z0-9_]+))?$`)

var timeUnits = map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}

var timeFormats = []string{FormatRFC3339, FormatRFC3339MS, FormatEpoch, FormatEpochMS, FormatDate}

type TimeRef struct {
	Today  bool
	Offset time.Duration
	Format string
}

type Instant struct{ T time.Time }

func NewInstant(t time.Time) Instant { return Instant{T: t.UTC().Truncate(time.Millisecond)} }

func (i Instant) String() string { return i.T.Format("2006-01-02T15:04:05.000Z") }

func IsTime(ref string) bool { return strings.HasPrefix(ref, TimePrefix) }

const timeForms = "write ${time.now} or ${time.today}, with an optional offset of whole seconds, minutes, hours or days such as -90s, +15m, -2h or -89d, and an optional format :rfc3339, :rfc3339_ms, :epoch, :epoch_ms or :date, such as ${time.now-90s:epoch_ms}"

func ParseTime(ref string) (TimeRef, error) {
	m := timeRE.FindStringSubmatch(ref)
	if m == nil {
		return TimeRef{}, fmt.Errorf("${%s} isn't a time reference: %s", ref, timeForms)
	}
	var tr TimeRef
	switch m[1] {
	case "now":
		tr.Format = FormatRFC3339
	case "today":
		tr.Today, tr.Format = true, FormatDate
	default:
		return TimeRef{}, fmt.Errorf("${%s}: %q isn't a time; %s", ref, m[1], timeForms)
	}
	if m[2] != "" {
		unit, ok := timeUnits[m[4]]
		if !ok {
			return TimeRef{}, fmt.Errorf("${%s}: %q isn't a unit of an offset; use s, m, h or d", ref, m[4])
		}
		if tr.Today && unit != timeUnits["d"] {
			return TimeRef{}, fmt.Errorf("${%s}: time.today moves in whole days, such as ${time.today-2d}; for an instant, use time.now, such as ${time.now-2h}", ref)
		}
		n, err := strconv.ParseInt(m[3], 10, 64)
		if err != nil || n == 0 || time.Duration(n) > maxTimeOffset/unit {
			return TimeRef{}, fmt.Errorf("${%s}: the offset must be at least 1 and at most 36600 days (about 100 years)", ref)
		}
		tr.Offset = time.Duration(n) * unit
		if m[2] == "-" {
			tr.Offset = -tr.Offset
		}
	}
	if m[5] != "" {
		if !contains(timeFormats, m[5]) {
			return TimeRef{}, fmt.Errorf("${%s}: %q isn't a time format; use %s", ref, m[5], strings.Join(timeFormats, ", "))
		}
		tr.Format = m[5]
	}
	return tr, nil
}

func (tr TimeRef) At(now Instant) any {
	t := now.T
	if tr.Today {
		t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	t = t.Add(tr.Offset)
	switch tr.Format {
	case FormatRFC3339MS:
		return t.Format("2006-01-02T15:04:05.000Z")
	case FormatEpoch:
		return json.Number(strconv.FormatInt(t.Unix(), 10))
	case FormatEpochMS:
		return json.Number(strconv.FormatInt(t.UnixMilli(), 10))
	case FormatDate:
		return t.Format("2006-01-02")
	}
	return t.Format("2006-01-02T15:04:05Z")
}

func (v Vars) timeValue(name string) (any, bool) {
	now, ok := v[TimeKey].(Instant)
	if !ok {
		return nil, false
	}
	tr, err := ParseTime(name)
	if err != nil {
		return nil, false
	}
	return tr.At(now), true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
