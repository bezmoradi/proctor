package fake

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	AllMethods  = "*"
	MaxFaultMsg = 4096
)

var grpcCodes = []string{"ABORTED", "ALREADY_EXISTS", "CANCELLED", "DATA_LOSS", "DEADLINE_EXCEEDED", "FAILED_PRECONDITION", "INTERNAL", "INVALID_ARGUMENT", "NOT_FOUND", "OUT_OF_RANGE", "PERMISSION_DENIED", "RESOURCE_EXHAUSTED", "UNAUTHENTICATED", "UNAVAILABLE", "UNIMPLEMENTED", "UNKNOWN"}

var grpcFailSchema = obj(map[string]any{
	"method":  str,
	"code":    map[string]any{"type": "string"},
	"message": map[string]any{"type": "string", "maxLength": MaxFaultMsg},
	"delay":   str,
	"times":   map[string]any{"type": "integer", "minimum": 1, "maximum": MaxTimes},
	"for":     str,
}, "method")

func methodTarget(method string) string {
	if method == AllMethods || method == "" {
		return methodsTarget
	}
	return methodsTarget + "/" + method
}

func validateGRPCFail(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{methodsTarget}}
	pr := problems{&r}
	m, ok := modeArgs(pr, p, grpcFailSchema, ModeGRPC, OpFail, "naming the method and the fault: code, delay or both")
	if !ok {
		return r
	}
	if v, ok := m["method"].(string); ok {
		switch {
		case refs.Has(v):
			pr.add(RuleArgs, "$.with.method", "method takes a method name written out, such as payments.v1.Payments/Charge, not a reference, so the step's target is fixed")
		case v != AllMethods && !methodRE.MatchString(v):
			pr.add(RuleArgs, "$.with.method", "method %q must be package.Service/Method, such as payments.v1.Payments/Charge, without a leading /, or %q for every call", v, AllMethods)
		default:
			r.Targets = []string{methodTarget(v)}
		}
	}
	for _, key := range []string{"code", "delay", "times", "for"} {
		if s, ok := m[key].(string); ok && refs.Has(s) {
			pr.add(RuleArgs, "$.with."+key, "%s can't be a reference; write it out", key)
		}
	}
	code, hasCode := m["code"]
	_, hasMessage := m["message"]
	_, hasDelay := m["delay"]
	switch {
	case code == "OK":
		pr.add(RuleArgs, "$.with.code", "code OK is a success, not a fault; give delay alone for a slow but normal answer")
	case hasCode && !refs.Has(fmt.Sprint(code)) && !contains(grpcCodes, fmt.Sprint(code)):
		pr.add(RuleArgs, "$.with.code", "code %v is not one of %s", code, strings.Join(grpcCodes, ", "))
	case hasMessage && !hasCode:
		pr.add(RuleArgs, "$.with.message", "message is the status message of the fault's code, so it needs a code")
	case !hasCode && !hasDelay:
		pr.add(RuleArgs, "$.with", "give the fault: code (with an optional message), delay, or delay before a code")
	}
	if s, ok := m["delay"].(string); ok && !refs.Has(s) {
		if d, err := duration.Parse(s); err != nil || d < MinDelay || d > MaxDelay {
			pr.add(RuleArgs, "$.with.delay", "delay %q must be a duration from 1ms to 10m, such as 5s", s)
		}
	}
	if s, ok := m["for"].(string); ok && !refs.Has(s) {
		if d, err := duration.Parse(s); err != nil || d < MinFor || d > MaxFor {
			pr.add(RuleArgs, "$.with.for", "for %q must be a duration from 1s to 1h, such as 5m", s)
		}
	}
	if s, ok := m["message"].(string); ok {
		checkRefs(pr, "$.with.message", s)
	}
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func contains(list []string, s string) bool {
	return slices.Contains(list, s)
}

func (d *Driver) grpcFail(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	var a struct {
		Method  string  `json:"method"`
		Code    *string `json:"code"`
		Message *string `json:"message"`
		Delay   *string `json:"delay"`
		Times   *int    `json:"times"`
		For     any     `json:"for"`
	}
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fail: %v (%s)", err, RuleArgs)
	}
	ttl, err := parseFor(a.For)
	if err != nil {
		return protocol.CallResult{}, err
	}
	delay, err := parseDelay(a.Delay)
	if err != nil {
		return protocol.CallResult{}, err
	}
	req := map[string]any{"method": a.Method, "ttl_ms": ttl.Milliseconds()}
	var parts []string
	if delay > 0 {
		req["delay_ms"] = delay
		parts = append(parts, "delay "+duration.Format(time.Duration(delay)*time.Millisecond))
	}
	if a.Code != nil {
		req["code"] = *a.Code
		parts = append(parts, "code "+*a.Code)
	}
	if a.Message != nil {
		req["message"] = *a.Message
	}
	if a.Times != nil {
		req["times"] = *a.Times
		parts = append(parts, fmt.Sprintf("%d times", *a.Times))
	}
	parts = append(parts, "for "+duration.Format(ttl))
	return d.post(ctx, control{
		op: OpFail, path: FaultsPath, noun: "fault",
		target:  func(out map[string]any) string { return methodsTarget + "/" + textOf(out, "method") },
		unknown: []string{"unknown_method"}, advice: "name a method the sim's protos define, or add it there",
		summary: func(c controlResult) string {
			return fmt.Sprintf("fail (%s: %s) -> fault %s until %s, after call %d", c.target, strings.Join(parts, ", "), c.id, c.expiresAt, c.lastSeq)
		},
	}, req, a.Method)
}
