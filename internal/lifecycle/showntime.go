package lifecycle

import (
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
)

func ShownTime(d time.Duration) string {
	switch {
	case d < 10*time.Millisecond:
		return duration.Format(d.Round(time.Microsecond * 100))
	case d < time.Second:
		return duration.Format(d.Round(time.Millisecond))
	case d < 10*time.Second:
		return duration.Format(d.Round(100 * time.Millisecond))
	}
	return duration.Format(d.Round(time.Second))
}
