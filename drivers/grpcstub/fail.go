package grpcstub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	MinDelay    = time.Millisecond
	MaxDelay    = 10 * time.Minute
	MinFor      = time.Second
	MaxFor      = time.Hour
	DefaultFor  = 10 * time.Minute
	MaxTimes    = 10000
	MaxFaultMsg = 4096
)

var Codes = []string{"ABORTED", "ALREADY_EXISTS", "CANCELLED", "DATA_LOSS", "DEADLINE_EXCEEDED", "FAILED_PRECONDITION", "INTERNAL", "INVALID_ARGUMENT", "NOT_FOUND", "OUT_OF_RANGE", "PERMISSION_DENIED", "RESOURCE_EXHAUSTED", "UNAUTHENTICATED", "UNAVAILABLE", "UNIMPLEMENTED", "UNKNOWN"}

var FailArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"method":  map[string]any{"type": "string"},
		"code":    map[string]any{"type": "string", "enum": Codes},
		"message": map[string]any{"type": "string", "maxLength": MaxFaultMsg},
		"delay":   map[string]any{"type": "string"},
		"times":   map[string]any{"type": "integer", "minimum": 1, "maximum": MaxTimes},
		"for":     map[string]any{"type": "string"},
	},
	"required":             []string{"method"},
	"additionalProperties": false,
}

var FailFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"id":         map[string]any{"type": "string"},
		"method":     map[string]any{"type": "string"},
		"active":     map[string]any{"type": "boolean"},
		"expires_at": map[string]any{"type": "string"},
		"last_seq":   map[string]any{"type": "integer", "minimum": 0},
	},
	"required":             []string{"id", "method", "active", "expires_at", "last_seq"},
	"additionalProperties": false,
}

func validateFail(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{MethodsTarget}}
	pr := problems{&r}
	m, ok := p.Args.(map[string]any)
	if !ok {
		pr.add("EXE-01", "$.with", "with must be an object naming the method and the fault: code, delay or both")
		return r
	}
	for _, msg := range schema.Check(FailArgsSchema, m, schema.AllowRefs) {
		pr.add("EXE-01", "$.with", "%s", msg)
	}
	if v, ok := m["method"].(string); ok && checkMethod(pr, "GRPCSTUB-01", "$.with.method", v, true) {
		r.Targets = []string{methodTarget(v)}
	}
	for _, key := range []string{"code", "delay", "times", "for"} {
		if s, ok := m[key].(string); ok && refs.Has(s) {
			pr.add("GRPCSTUB-01", "$.with."+key, "%s can't be a reference; write it out", key)
		}
	}
	code, hasCode := m["code"]
	_, hasMessage := m["message"]
	_, hasDelay := m["delay"]
	switch {
	case code == "OK":
		pr.add("GRPCSTUB-01", "$.with.code", "code OK is a success, not a fault; give delay alone for a slow but normal answer")
	case hasMessage && !hasCode:
		pr.add("GRPCSTUB-01", "$.with.message", "message is the status message of the fault's code, so it needs a code")
	case !hasCode && !hasDelay:
		pr.add("GRPCSTUB-01", "$.with", "give the fault: code (with an optional message), delay, or delay before a code")
	}
	if s, ok := m["delay"].(string); ok && !refs.Has(s) {
		if d, err := time.ParseDuration(s); err != nil || d < MinDelay || d > MaxDelay {
			pr.add("GRPCSTUB-01", "$.with.delay", "delay %q must be a duration from 1ms to 10m, such as 5s", s)
		}
	}
	if s, ok := m["for"].(string); ok && !refs.Has(s) {
		if d, err := time.ParseDuration(s); err != nil || d < MinFor || d > MaxFor {
			pr.add("GRPCSTUB-01", "$.with.for", "for %q must be a duration from 1s to 1h, such as 5m", s)
		}
	}
	if s, ok := m["message"].(string); ok {
		checkRefs(pr, "GRPCSTUB-01", "$.with.message", s)
	}
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func sortedNames(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type failArgs struct {
	Method  string  `json:"method"`
	Code    *string `json:"code"`
	Message *string `json:"message"`
	Delay   *string `json:"delay"`
	Times   *int    `json:"times"`
	For     *string `json:"for"`
}

type faultRequest struct {
	Method  string `json:"method"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	DelayMS int64  `json:"delay_ms,omitempty"`
	Times   int    `json:"times,omitempty"`
	TTLMS   int64  `json:"ttl_ms"`
}

func (d *Driver) fail(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	var a failArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fail: %v", err)
	}
	req := faultRequest{Method: a.Method, TTLMS: DefaultFor.Milliseconds()}
	var parts []string
	if a.Delay != nil {
		dl, err := time.ParseDuration(*a.Delay)
		if err != nil || dl < MinDelay || dl > MaxDelay {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "GRPCSTUB-01: delay %q must be a duration from 1ms to 10m", *a.Delay)
		}
		req.DelayMS = dl.Milliseconds()
		parts = append(parts, "delay "+dl.String())
	}
	if a.Code != nil {
		req.Code = *a.Code
		parts = append(parts, "code "+*a.Code)
	}
	if a.Message != nil {
		req.Message = *a.Message
	}
	if a.Times != nil {
		req.Times = *a.Times
		parts = append(parts, fmt.Sprintf("%d times", *a.Times))
	}
	if a.For != nil {
		dur, err := time.ParseDuration(*a.For)
		if err != nil || dur < MinFor || dur > MaxFor {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "GRPCSTUB-01: for %q must be a duration from 1s to 1h", *a.For)
		}
		req.TTLMS = dur.Milliseconds()
	}
	parts = append(parts, "for "+(time.Duration(req.TTLMS)*time.Millisecond).String())
	payload, err := json.Marshal(req)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fail: %v", err)
	}
	status, body, err := d.do(ctx, http.MethodPost, FaultsPath, payload)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusConflict && se.Fault != nil:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "GRPCSTUB-03: a fault on %s would overlap the active fault %s on %s, which expires at %s; a fault an earlier scenario or run left behind blocks a new one until it expires or is deleted with DELETE %s/%s", a.Method, se.Fault.ID, se.Fault.Method, se.Fault.ExpiresAt, FaultsPath, se.Fault.ID)
	case status == http.StatusNotFound && se.Code == "unknown_method":
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "GRPCSTUB-02: %s; name a method the sim's protos define, or add it there", se.Error)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "POST %s answered 404; the endpoint must be %s", FaultsPath, SimName)
	case status == http.StatusBadRequest:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "GRPCSTUB-01: the sim refused the fault: %s", se.Error)
	case status != http.StatusCreated:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s answered %d: %s", FaultsPath, status, se.Error)
	}
	var out struct {
		ID        string  `json:"id"`
		Method    string  `json:"method"`
		ExpiresAt string  `json:"expires_at"`
		LastSeq   *uint64 `json:"last_seq"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ID == "" || out.LastSeq == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s: the answer is not a fault from %s", FaultsPath, SimName)
	}
	d.open[out.ID] = out.Method
	return protocol.CallResult{
		Fact:   map[string]any{"id": out.ID, "method": out.Method, "active": true, "expires_at": out.ExpiresAt, "last_seq": *out.LastSeq},
		Handle: out.ID,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("fail (%s: %s) -> fault %s until %s, after call %d", out.Method, strings.Join(parts, ", "), out.ID, out.ExpiresAt, *out.LastSeq),
			RequestExcerpt: "POST " + FaultsPath + "\n" + string(payload),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}
