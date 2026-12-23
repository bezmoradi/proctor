package discover

import (
	"fmt"
	"time"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/lifecycle"
)

type pace struct {
	planned, made, ran int
	took               time.Duration
	warned             bool
}

func (p *pace) add(took time.Duration, ran int) {
	p.took += took
	p.ran += ran
}

func (p *pace) each() time.Duration {
	if p.ran == 0 {
		return 0
	}
	return p.took / time.Duration(p.ran)
}

func (p *pace) needs(cases int) time.Duration {
	return p.each() * time.Duration(cases)
}

func (p *pace) clause() string {
	if p.ran == 0 {
		return ""
	}
	return fmt.Sprintf(": a case took %s, so the %d the campaign asks for need about %s; raise budget.wall or lower budget.cases", lifecycle.ShownTime(p.each()), p.planned, lifecycle.ShownTime(p.needs(p.planned)))
}

func (e *engine) warnPace(p *pace) {
	end, ok := e.wall.Deadline()
	left := p.planned - p.made
	if p.warned || !ok || left <= 0 || p.ran == 0 || e.wall.Err() != nil {
		return
	}
	room := time.Until(end)
	if p.needs(left) <= room {
		return
	}
	p.warned = true
	e.note("WARNING: a case takes %s, so the %s left need about %s, but budget.wall leaves %s: expect an inconclusive run; raise budget.wall or lower budget.cases", lifecycle.ShownTime(p.each()), plural.Count(left, "case"), lifecycle.ShownTime(p.needs(left)), lifecycle.ShownTime(max(room, 0)))
}

func (e *engine) cutOff(n int, state func(i int) (notRun, unjudged bool)) int {
	if e.wall.Err() == nil {
		return -1
	}
	for i := n - 1; i >= 0; i-- {
		notRun, unjudged := state(i)
		switch {
		case notRun:
		case unjudged:
			return i
		default:
			return -1
		}
	}
	return -1
}
