package fake

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/plural"
)

type receivedArgs struct {
	After        any            `json:"after"`
	Where        map[string]any `json:"where"`
	TextContains *string        `json:"text_contains"`
	File         *string        `json:"file"`
}

func (d *Driver) scope(p protocol.CallParams) (fakerec.Scope, receivedArgs, error) {
	var a receivedArgs
	if p.Args != nil {
		if err := protocol.Decode(p.Args, &a); err != nil {
			return fakerec.Scope{}, a, protocol.Lastingf(protocol.CauseInvalidRequest, "received: with: %v (%s)", err, RuleArgs)
		}
	}
	after, err := fakerec.AfterValue(a.After)
	if err != nil {
		return fakerec.Scope{}, a, protocol.Lastingf(protocol.CauseInvalidRequest, "received: %v (%s)", err, RuleArgs)
	}
	var w fakerec.Where
	if a.Where != nil {
		if w, err = fakerec.ParseWhere(a.Where); err != nil {
			return fakerec.Scope{}, a, protocol.Lastingf(protocol.CauseInvalidRequest, "received: %v (%s)", err, RuleArgs)
		}
	}
	if a.TextContains != nil && *a.TextContains == "" {
		return fakerec.Scope{}, a, protocol.Lastingf(protocol.CauseInvalidRequest, "received: text_contains is empty (%s)", RuleArgs)
	}
	return fakerec.Scope{After: after, Where: w, Text: a.TextContains}, a, nil
}

func (d *Driver) receivedSim(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	sc, a, err := d.scope(p)
	if err != nil {
		return protocol.CallResult{}, err
	}
	if a.File != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "received: file is for modes custom and spy (%s)", RuleArgs)
	}
	if err := d.checkNamed(ctx, sc); err != nil {
		return protocol.CallResult{}, err
	}
	target := ReceivedPath
	if q := sc.Values(); len(q) > 0 {
		target += "?" + q.Encode()
	}
	ans, err := d.read(ctx, target)
	if err != nil {
		return protocol.CallResult{}, err
	}
	if err := d.unbuiltForRead(ctx, sc, a.After != nil); err != nil {
		return protocol.CallResult{}, err
	}
	return protocol.CallResult{
		Fact: ans.Fact(),
		Evidence: protocol.Evidence{
			Summary:        d.summary(sc, ans),
			RequestExcerpt: "GET " + target,
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}

func (d *Driver) read(ctx context.Context, target string) (fakerec.Answer, error) {
	status, body, err := d.do(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fakerec.Answer{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusBadRequest && strings.HasPrefix(se.Code, "unknown_"):
		return fakerec.Answer{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %s; name one the sim's settings file has, or add it there", RuleUnknown, se.Error)
	case status == http.StatusBadRequest:
		return fakerec.Answer{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: the sim refused the read: %s", RuleArgs, se.Error)
	case status == http.StatusNotFound:
		return fakerec.Answer{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered 404; the endpoint must be %s", ReceivedPath, d.simName())
	case status != http.StatusOK:
		return fakerec.Answer{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d: %s", ReceivedPath, status, se.Error)
	}
	ans, err := fakerec.DecodeAnswer(body)
	if err != nil {
		return fakerec.Answer{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: the answer is not %s's record log: %v", ReceivedPath, d.simName(), err)
	}
	return ans, nil
}

func (d *Driver) summary(sc fakerec.Scope, a fakerec.Answer) string {
	noun := d.spec.noun
	if a.Count != 1 {
		noun += "s"
		if before, ok := strings.CutSuffix(d.spec.noun, "y"); ok {
			noun = before + "ies"
		}
	}
	s := fmt.Sprintf("received (%s) -> %d %s, last_seq %d", sc.Describe(), a.Count, noun, a.LastSeq)
	if a.Unmatched > 0 {
		s += fmt.Sprintf(", %d unmatched", a.Unmatched)
	}
	if a.PartialBytes > 0 {
		s += ", and " + plural.Count(int(a.PartialBytes), "byte") + " of a last line without its line break, not read yet"
	}
	if a.Overflow {
		s += " (overflow)"
	}
	return s
}

func (d *Driver) checkNamed(ctx context.Context, sc fakerec.Scope) error {
	type check struct {
		path  string
		what  string
		names func(simRoutes) []string
	}
	var checks []check
	switch d.mode {
	case ModeHTTP, ModeWS:
		checks = []check{{"$.route", "route", simRoutes.routeIDs}}
	case ModeMCP:
		checks = []check{{"$.server", "server", simRoutes.serverIDs}}
	case ModeGRPC:
		checks = []check{{"$.method", "method", func(rs simRoutes) []string { return rs.Methods }}}
	case ModeOIDC:
		checks = []check{{"$.client", "client", func(rs simRoutes) []string { return rs.Clients }}, {"$.user", "user", simRoutes.userNames}}
	case ModeMail:
		checks = []check{{"$.user", "user", simRoutes.userNames}}
	}
	var rs *simRoutes
	for _, c := range checks {
		v, has := sc.Where.Exact(c.path)
		s, isText := v.(string)
		if !has || !isText {
			continue
		}
		if rs == nil {
			got, err := d.routes(ctx)
			if err != nil {
				return err
			}
			rs = &got
		}
		names := c.names(*rs)
		if !slices.Contains(names, s) {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %s %q is not in the sim's settings file (sha256 %s), so no entry can match it; it has %s; name one of them, or add it there", RuleUnknown, c.what, s, orNone(rs.SHA256), orNone(strings.Join(names, ", ")))
		}
	}
	return nil
}
