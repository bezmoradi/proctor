package runner

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"proctor/internal/model"
	"proctor/internal/parallel"
	"proctor/internal/runlog"
)

const (
	maxDriverCopies    = 4
	stepsPerDriverCopy = 500
)

type stepQuestion struct {
	at    model.StepRef
	where string
	step  model.Step
	setup bool
	asked bool
	info  model.StepInfo
	err   error
}

func (q *stepQuestion) unanswered() bool {
	return !q.asked || q.driverStopped()
}

func (q *stepQuestion) driverStopped() bool {
	return brokenClient(q.err) && !errors.Is(q.err, protocol.ErrUnreadable)
}

func (sess *session) ask(ctx context.Context, h *host, q *stepQuestion) {
	q.info, q.err = sess.validateStep(ctx, h, q.step, q.setup)
	q.asked = true
	if q.driverStopped() {
		runlog.From(ctx).Warn("driver stopped while its steps were checked", "driver", h.name, "problem", sess.scrub.clean(q.err.Error()), "stderr", sess.lastWords(h))
	}
}

func (sess *session) askTwice(ctx context.Context, h *host, q *stepQuestion) {
	sess.ask(ctx, h, q)
	if h.repo || !errors.Is(q.err, protocol.ErrTimeout) || ctx.Err() != nil {
		return
	}
	rec := DriverRestart{After: "checking " + q.where, Before: "checking it once more", At: time.Now().UTC().Format(time.RFC3339Nano), Result: RestartDone}
	if msg := sess.startAgain(ctx, h); msg != "" {
		rec.Result, rec.Message = RestartFailed, sess.scrub.clean(msg)
	} else {
		sess.ask(ctx, h, q)
	}
	h.restarts = append(h.restarts, rec)
}

func driverCopies(h *host, steps, instances int) int {
	if h.repo {
		return 1
	}
	cores := runtime.GOMAXPROCS(0) / max(instances, 1)
	return max(min(maxDriverCopies, cores, steps/stepsPerDriverCopy), 1)
}

func (sess *session) askDriver(ctx context.Context, h *host, questions []*stepQuestion) {
	hosts := make([]*host, driverCopies(h, len(questions), sess.opt.Instances))
	hosts[0] = h
	for i := range hosts[1:] {
		hosts[i+1] = &host{name: h.name, official: h.official, mode: h.mode, path: h.path, policy: h.policy, conn: h.conn, secrets: h.secrets, further: true}
	}
	wanted := h.answers()
	failures := make([]string, len(hosts))
	var stopped error
	var next atomic.Int64
	askInTurn := func(by *host) error {
		for i := int(next.Add(1)) - 1; i < len(questions); i = int(next.Add(1)) - 1 {
			if by == h {
				sess.askTwice(ctx, by, questions[i])
			} else {
				sess.ask(ctx, by, questions[i])
			}
			if questions[i].unanswered() {
				return questions[i].err
			}
		}
		return nil
	}
	parallel.Each(len(hosts), func(i int) {
		if i == 0 {
			stopped = askInTurn(h)
			return
		}
		by := hosts[i]
		defer by.closeKeepingStderr()
		if failures[i] = sess.startCopy(ctx, by, wanted); failures[i] != "" {
			return
		}
		if err := askInTurn(by); err != nil {
			failures[i] = err.Error()
		}
	})
	for _, q := range questions {
		if !q.unanswered() {
			continue
		}
		if stopped != nil {
			q.asked, q.err = true, stopped
			continue
		}
		sess.askTwice(ctx, h, q)
		if q.unanswered() {
			stopped = q.err
		}
	}
	for i, by := range hosts[1:] {
		h.saidBefore = append(h.saidBefore, by.saidBefore...)
		h.shutdown = append(h.shutdown, by.shutdown...)
		if failures[i+1] != "" {
			h.shutdown = append(h.shutdown, fmt.Sprintf("a further copy of it, started to check the steps sooner, failed, so the first one checked its steps: %s", failures[i+1]))
		}
	}
}

func (sess *session) startCopy(ctx context.Context, by *host, wanted startAnswers) string {
	var probs problems
	sess.start(ctx, by, by.policy, by.conn, by.secrets, &probs)
	switch {
	case len(probs.msgs) > 0:
		return strings.Join(probs.msgs, "; ")
	case !reflect.DeepEqual(by.answers(), wanted):
		return "its hello, operations or policy entries differ from the first one's"
	}
	return ""
}

type startAnswers struct {
	hello   protocol.HelloResult
	ops     map[string]protocol.Operation
	entries map[string]protocol.PolicyEntry
}

func (h *host) answers() startAnswers {
	return startAnswers{hello: h.hello, ops: h.ops, entries: h.entries}
}
