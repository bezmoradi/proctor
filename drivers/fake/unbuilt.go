package fake

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/fakerec"
)

func (d *Driver) unbuiltForRead(ctx context.Context, sc fakerec.Scope, since bool) error {
	from, known := sc.After, since
	for _, o := range d.open {
		if o.answers && !o.left && (!known || o.since < from) {
			from, known = o.since, true
		}
	}
	if !known {
		return nil
	}
	return d.unbuiltAfter(ctx, from)
}

func (d *Driver) unbuiltSinceOpen(ctx context.Context, o opened) error {
	if !o.answers {
		return nil
	}
	return d.unbuiltAfter(ctx, o.since)
}

func (d *Driver) unbuiltAfter(ctx context.Context, seq uint64) error {
	if d.mode != ModeHTTP {
		return nil
	}
	status, body, err := d.do(ctx, http.MethodGet, fakerec.UnbuiltPath+"?after="+strconv.FormatUint(seq, 10), nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d: %s", fakerec.UnbuiltPath, status, readSimError(body).Error)
	}
	var said fakerec.UnbuiltReport
	if err := json.Unmarshal(body, &said); err != nil {
		return protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: the answer is not %s's: %v", fakerec.UnbuiltPath, d.simName(), err)
	}
	if said.LastSeq == nil {
		return protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: the answer has no last_seq; the endpoint must be %s", fakerec.UnbuiltPath, d.simName())
	}
	a := said.First
	if a == nil {
		return nil
	}
	for id, o := range d.open {
		o.since = max(o.since, *said.LastSeq)
		d.open[id] = o
	}
	return protocol.Lastingf(protocol.CauseInvalidRequest, "%s: the sim couldn't answer %s %s (request %d, route %s) as told, and sent 500 instead: %s", RuleUnbuilt, a.Method, a.Path, a.Seq, a.Route, a.Why)
}
