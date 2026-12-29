package fake

import (
	"context"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/fakerec"
)

const unbuiltField = "unbuilt"

func (d *Driver) unbuiltForRead(ctx context.Context, sc fakerec.Scope, since bool) error {
	from, known := sc.After, since
	for _, o := range d.open {
		if o.answers && (!known || o.since < from) {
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
	where, err := fakerec.ParseWhere(map[string]any{"$." + unbuiltField: map[string]any{fakerec.OpMatches: "(?s).+"}})
	if err != nil {
		return protocol.Errorf(protocol.CauseDriverFailed, "asking for answers that couldn't be built: %v", err)
	}
	ans, err := d.read(ctx, ReceivedPath+"?"+fakerec.Scope{After: seq, Where: where}.Values().Encode())
	if err != nil {
		return err
	}
	if len(ans.Entries) == 0 {
		return nil
	}
	for id, o := range d.open {
		o.since = max(o.since, ans.LastSeq)
		d.open[id] = o
	}
	e := ans.Entries[0]
	return protocol.Lastingf(protocol.CauseInvalidRequest, "%s: the sim couldn't answer %v %v (request %v, route %v) as told, and sent 500 instead: %v", RuleUnbuilt, e["method"], e["path"], e[fakerec.FieldSeq], e["route"], e[unbuiltField])
}
