package lifecycle

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
)

const shortestLook = 100 * time.Millisecond

type Limit struct {
	Time      time.Duration
	Flag      string
	Processor time.Duration
}

func (l Limit) Reached(ctx context.Context, pid int) (after string, err error) {
	clock := time.NewTimer(l.Time)
	defer clock.Stop()
	look := time.NewTimer(l.Processor)
	defer look.Stop()
	if l.Processor == 0 {
		look.Stop()
	}
	for {
		select {
		case <-ctx.Done():
			return "", nil
		case <-clock.C:
			return duration.Format(l.Time), nil
		case <-look.C:
			used, runs, err := processorTime(ctx, pid)
			switch {
			case ctx.Err() != nil:
				return "", nil
			case err != nil:
				return "", fmt.Errorf("the processor time of process %d can't be read: %w", pid, err)
			case used >= l.Processor:
				return duration.Format(l.Processor) + " of processor time", nil
			case runs:
				look.Reset(max(l.Processor-used, shortestLook))
			}
		}
	}
}

func seconds(n float64) time.Duration { return time.Duration(math.Round(n * float64(time.Second))) }
