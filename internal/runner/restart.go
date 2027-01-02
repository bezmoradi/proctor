package runner

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"proctor/internal/model"
	"proctor/internal/runlog"
)

const (
	RestartDone   = "restarted"
	RestartFailed = "failed"

	officialTOTP = "totp"
)

type DriverRestart struct {
	After   string `json:"after"`
	Before  string `json:"before"`
	At      string `json:"at"`
	Result  string `json:"result"`
	Message string `json:"message,omitempty"`

	label, step, handle string
}

func (r *Runner) markDead(h *host) {
	r.markDeadAt(h, r.atStep, "")
}

func (r *Runner) markDeadClosing(h *host, name, handle string) {
	r.markDeadAt(h, "close "+name, handle)
}

func (r *Runner) markDeadAt(h *host, step, handle string) {
	h.dead = true
	if h.deadBy == "" {
		h.deadBy, h.deadLabel, h.deadStep, h.deadHandle = r.at, r.at, step, handle
		if step != "" {
			h.deadBy += "/" + step
		}
	}
}

func (r *Runner) revive(ctx context.Context, before string) {
	r.reviveHosts(ctx, before, r.sess.ordered())
}

func (r *Runner) reviveInTable(ctx context.Context, before string, table *tableWindow) {
	var hosts []*host
	for _, h := range r.sess.ordered() {
		if h.restartable() && !h.remembersRows() {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 {
		return
	}
	if table != nil {
		r.pauseLogs(ctx, table.w)
		defer r.resumeLogs(ctx, table.w)
	}
	r.reviveHosts(ctx, before, hosts)
}

func (h *host) restartable() bool {
	return h.dead && !h.closed && h.stopped == ""
}

func (h *host) remembersRows() bool {
	return h.repo || h.official == officialTOTP
}

func (r *Runner) reviveHosts(ctx context.Context, before string, hosts []*host) {
	if ctx.Err() != nil {
		return
	}
	for _, h := range hosts {
		if !h.restartable() {
			continue
		}
		rec := DriverRestart{After: h.deadBy, Before: before, At: time.Now().UTC().Format(time.RFC3339Nano), label: h.deadLabel, step: h.deadStep, handle: h.deadHandle}
		log := runlog.From(ctx).With("driver", h.name, "after", h.deadBy)
		log.Warn("driver stopped, so it is started again")
		if msg := r.restart(ctx, h); msg != "" {
			rec.Result, rec.Message = RestartFailed, r.scrub.clean(msg)
			log.Warn("driver couldn't be started again", "problem", rec.Message)
			h.stopped = h.deadBy
		} else {
			rec.Result = RestartDone
			h.dead, h.deadBy, h.deadLabel, h.deadStep, h.deadHandle = false, "", "", "", ""
		}
		h.restarts = append(h.restarts, rec)
	}
}

func (sess *session) startAgain(ctx context.Context, h *host) string {
	old := h.client
	h.closeClient()
	h.saidBefore = append(h.saidBefore, saidBy(old))
	h.client = nil
	first := h.answers()
	var probs problems
	sess.start(ctx, h, h.policy, h.conn, h.secrets, &probs)
	if len(probs.msgs) > 0 {
		h.closeKeepingStderr()
		return strings.Join(probs.msgs, "; ")
	}
	switch {
	case !reflect.DeepEqual(first.hello, h.hello) || !reflect.DeepEqual(first.ops, h.ops):
		h.closeKeepingStderr()
		return "the driver started again, but its hello or operations differ from the first start's"
	case !reflect.DeepEqual(first.entries, h.entries):
		h.closeKeepingStderr()
		return "the driver started again, but its policy entries differ from the first start's"
	}
	return ""
}

func (r *Runner) restart(ctx context.Context, h *host) string {
	if msg := r.sess.startAgain(ctx, h); msg != "" {
		return msg
	}
	if msg := r.readyHost(ctx, h); msg != "" {
		h.closeKeepingStderr()
		return msg
	}
	proofs, violations, msg := r.proveHost(ctx, h)
	switch {
	case msg != "":
		h.closeKeepingStderr()
		return msg
	case len(violations) > 0:
		h.closeKeepingStderr()
		return strings.Join(violations, "; ")
	case !sameProofs(proofs, h.proofs):
		h.closeKeepingStderr()
		return "the driver started again, but its proofs differ from the first start's"
	}
	return ""
}

func (h *host) closeKeepingStderr() {
	if h.client == nil {
		return
	}
	h.closeClient()
	h.saidBefore = append(h.saidBefore, saidBy(h.client))
	h.client = nil
	h.dead = true
}

func (h *host) closeClient() {
	if err := h.client.Close(); err != nil {
		h.shutdown = append(h.shutdown, err.Error())
	}
	h.removeContainer()
}

func (r *Runner) stoppedDriver(sc model.Scenario) *host {
	for _, st := range allSteps(sc) {
		name, _, ok := model.SplitDo(st.Do)
		if !ok {
			continue
		}
		if h := r.sess.hosts[name]; h != nil && h.stopped != "" {
			return h
		}
	}
	return nil
}

func sameTable(scs []model.Scenario, i, j int) bool {
	if j < 0 || j >= len(scs) {
		return false
	}
	a, b := scs[i].Case, scs[j].Case
	return a != nil && b != nil && a.Key == b.Key
}

func stoppedMessage(h *host) string {
	return fmt.Sprintf("driver %s was stopped after %s and couldn't be started again", h.name, h.stopped)
}

func sameProofs(a, b []Proof) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Status != b[i].Status {
			return false
		}
	}
	return true
}

func (r *Runner) noteRestarts(out *Outcome) {
	for _, h := range r.sess.ordered() {
		for _, rs := range h.restarts {
			note := fmt.Sprintf("; Proctor started driver %s again before %s", h.name, rs.Before)
			if rs.Result != RestartDone {
				note = fmt.Sprintf("; driver %s couldn't be started again: %s", h.name, rs.Message)
			}
			for i := range out.Scenarios {
				sc := &out.Scenarios[i]
				label := sc.ID
				if sc.Table != "" {
					label = sc.Table + "/" + sc.ID
				}
				if label != rs.label {
					continue
				}
				if rs.handle != "" {
					for j := range sc.Handles {
						hr := &sc.Handles[j]
						if hr.Handle == rs.handle && hr.Driver == h.name && hr.Close == HandleFailed {
							hr.Message += note
						}
					}
					continue
				}
				for j := range sc.Steps {
					st := &sc.Steps[j]
					if st.ID == rs.step && st.Driver == h.name && st.Result == Error {
						st.Message += note
					}
				}
			}
		}
	}
}
