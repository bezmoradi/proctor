package runner

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"proctor/internal/model"
	"proctor/internal/runlog"
)

const (
	HandleClosed = "closed"
	HandleFailed = "failed"
	HandleGone   = "gone"
)

type HandleRecord struct {
	Name     string `json:"name,omitempty"`
	Driver   string `json:"driver"`
	OpenedBy string `json:"opened_by"`
	Handle   string `json:"handle"`
	Close    string `json:"close"`
	Message  string `json:"message,omitempty"`

	asked bool
}

type openHandle struct {
	name, step, id string
	h              *host
}

type handleSet struct {
	window    uint64
	open      map[string]*openHandle
	order     []*openHandle
	missing   map[string]string
	firstActs map[string]fakeAct
}

type fakeAct struct {
	step string
	seq  uint64
}

func newHandleSet() *handleSet {
	return &handleSet{window: windows.Add(1), open: map[string]*openHandle{}, missing: map[string]string{}, firstActs: map[string]fakeAct{}}
}

func (hs *handleSet) keep(st model.Step, h *host, op protocol.Operation, id string) *protocol.Error {
	ref := &openHandle{name: st.As, step: st.ID, id: id, h: h}
	hs.order = append(hs.order, ref)
	switch {
	case !op.OpensHandle:
		ref.name = ""
		return protocol.Errorf(protocol.CauseDriverFailed, "driver %s returned a handle for %s, which doesn't declare opens_handle; the handle is closed at the end of the scenario", h.name, op.Name)
	case st.As == "":
		return protocol.Errorf(protocol.CauseDriverFailed, "driver %s returned a handle for step %s, which has no as to name it; the handle is closed at the end of the scenario", h.name, st.ID)
	case hs.open[st.As] != nil:
		ref.name = ""
		return protocol.Errorf(protocol.CauseDriverFailed, "driver %s returned a second handle for %q; the extra handle is closed at the end of the scenario", h.name, st.As)
	}
	for _, other := range hs.order[:len(hs.order)-1] {
		if other.h == h && other.id == id {
			hs.order = hs.order[:len(hs.order)-1]
			return protocol.Errorf(protocol.CauseDriverFailed, "driver %s returned handle %q for %q, but it already returned it for %q", h.name, id, st.As, other.name)
		}
	}
	hs.open[st.As] = ref
	delete(hs.missing, st.As)
	return nil
}

func (hs *handleSet) use(name string, h *host) (*openHandle, string) {
	ref := hs.open[name]
	switch {
	case ref != nil && ref.h != h:
		return nil, fmt.Sprintf("on %q: the handle belongs to driver %s, not %s", name, ref.h.name, h.name)
	case ref != nil:
		return ref, ""
	case hs.missing[name] != "":
		return nil, fmt.Sprintf("on %q: the handle isn't open, because driver %s returned no handle to step %s (as %q); see that step's fact", name, h.name, hs.missing[name], name)
	}
	return nil, fmt.Sprintf("on %q: no earlier step of this scenario opened a handle with that name", name)
}

func noteFailedCloses(res *ScenarioResult) {
	if res.Result != Pass {
		return
	}
	var said, failed, gone, goneDrivers []string
	for _, h := range res.Handles {
		name := h.Name
		if name == "" {
			name = "(unnamed)"
		}
		what := fmt.Sprintf("%s (driver %s, opened by %s)", name, h.Driver, h.OpenedBy)
		switch {
		case h.asked:
			said = append(said, "closing the handle "+what+" showed a fault of the scenario: "+h.Message)
		case h.Close == HandleFailed:
			failed = append(failed, what)
		case h.Close == HandleGone:
			gone = append(gone, what)
			if !slices.Contains(goneDrivers, h.Driver) {
				goneDrivers = append(goneDrivers, h.Driver)
			}
		}
	}
	if len(failed)+len(gone) > 0 {
		said = append(said, leftOpen(failed, gone, goneDrivers))
	}
	if len(said) == 0 {
		return
	}
	res.Result, res.Reason, res.Cause = Error, ReasonHandleCloseFailed, ""
	res.Message = "the scenario's steps passed, but " + strings.Join(said, "; and ")
}

func leftOpen(failed, gone, goneDrivers []string) string {
	var parts []string
	if len(failed) > 0 {
		parts = append(parts, "closing "+handlesText(failed)+" failed")
	}
	if len(gone) > 0 {
		drivers, confirm := "driver "+goneDrivers[0]+" was", "it was"
		if len(goneDrivers) > 1 {
			drivers = "drivers " + strings.Join(goneDrivers, ", ") + " were"
		}
		if len(gone) > 1 {
			confirm = "they were"
		}
		parts = append(parts, fmt.Sprintf("%s couldn't be closed, since %s gone, so Proctor can't confirm %s closed", handlesText(gone), drivers, confirm))
	}
	opened, says := "it", "the handle's close message says why"
	if len(failed)+len(gone) > 1 {
		opened, says = "they", "each handle's close message says why"
	}
	return fmt.Sprintf("%s; what %s opened, such as a process or a connection, may still be running and reach later scenarios, and %s", strings.Join(parts, ", and "), opened, says)
}

func handlesText(list []string) string {
	if len(list) == 1 {
		return "the handle " + list[0]
	}
	return "the handles " + strings.Join(list, ", ")
}

func (r *Runner) closeHandles(ctx context.Context, hs *handleSet) []HandleRecord {
	var out []HandleRecord
	brokeAt := map[*host]string{}
	for _, ref := range slices.Backward(hs.order) {

		rec := HandleRecord{Name: ref.name, Driver: ref.h.name, OpenedBy: ref.step, Handle: ref.id}
		if ref.h.dead || ref.h.closed {
			rec.Close, rec.Message = HandleGone, goneMessage(ref.h, brokeAt[ref.h])
			rec.warn(ctx)
			out = append(out, rec)
			continue
		}
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), handleCloseWait)
		err := r.sess.withStderr(ref.h.client, ref.h.client.Call(cctx, protocol.MethodClose, protocol.CloseParams{Handle: ref.id}, nil))
		cancel()
		if err != nil {
			if brokenClient(err) {
				brokeAt[ref.h] = rec.Name
				if brokeAt[ref.h] == "" {
					brokeAt[ref.h] = "(unnamed)"
				}
				r.markDeadClosing(ref.h, brokeAt[ref.h], ref.id)
			}
			pe := asProtocolError(err)
			rec.Close, rec.Message = HandleFailed, pe.Data.Cause+": "+pe.Message
			rec.asked = pe.Data.Cause == protocol.CauseInvalidRequest
			rec.warn(ctx)
		} else {
			rec.Close = HandleClosed
		}
		out = append(out, rec)
	}
	return out
}

func (rec HandleRecord) warn(ctx context.Context) {
	runlog.From(ctx).Warn("handle not closed", "name", rec.Name, "driver", rec.Driver, "opened_by", rec.OpenedBy, "close", rec.Close, "message", rec.Message)
}

func goneMessage(h *host, brokeAt string) string {
	const tail = ", so close wasn't sent and Proctor can't confirm the handle was closed"
	switch {
	case brokeAt != "":
		return fmt.Sprintf("driver %s stopped when Proctor closed the handle %s%s", h.name, brokeAt, tail)
	case h.deadBy != "":
		return fmt.Sprintf("driver %s stopped at %s%s", h.name, h.deadBy, tail)
	}
	return fmt.Sprintf("driver %s had stopped%s", h.name, tail)
}
