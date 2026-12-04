package grpc

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const (
	runIDRef       = "run.id"
	codePath       = "$.code"
	codeNumberPath = "$.code_number"
	durationPath   = "$.duration_ms"
	responsePath   = "$.response"
	responsesPath  = "$.responses"
	countPath      = "$.count"
	overflowPath   = "$.overflow"
	overflowWhy    = "$.overflow_reason"
	headersPath    = "$.headers"
	trailersPath   = "$.trailers"
)

var savedNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindObserve, Problems: []protocol.Problem{}, Refs: []string{}}}
	if p.Op != OpCall {
		v.add("EXE-01", "$.do", "the grpc driver has no operation %q; it has %s", p.Op, OpCall)
		return v.r, nil
	}
	v.r.Refs = refs.NamesIn(p.Args)
	refuseFill(v.add, "$.with", p.Args, "a gRPC call")
	args, _ := p.Args.(map[string]any)
	if len(schema.Check(CallArgs, p.Args, schema.AllowRefs)) > 0 {
		return v.r, nil
	}
	md := d.checkMethod(v, args)
	v.checkMetadata(args)
	v.checkExpect(p, md)
	if md == nil {
		return v.r, nil
	}
	svc, _ := args["service"].(string)
	key, e := d.policy.entryFor(svc, string(md.Name()))
	if e == nil {
		v.add(DeclareRule, "$.with.method", "method %s/%s isn't declared in the grpc driver's policy (%s); declare it under methods, or its service as %s/*, with its kind and targets", svc, md.Name(), d.policy.declared(), svc)
		return v.r, nil
	}
	v.r.Uses = []string{methodKey(key)}
	v.entry(p, e, "method/"+svc+"/"+string(md.Name()))
	v.checkMessages(d, args, md)
	return v.r, nil
}

func (d *Driver) checkMethod(v *validation, args map[string]any) protoreflect.MethodDescriptor {
	svc, _ := args["service"].(string)
	method, _ := args["method"].(string)
	switch {
	case refs.Has(svc):
		v.add(ArgRule, "$.with.service", "service must be written as a value, not through ${...}, since it decides whether the step reads or acts")
		return nil
	case refs.Has(method):
		v.add(ArgRule, "$.with.method", "method must be written as a value, not through ${...}, since it decides whether the step reads or acts")
		return nil
	case strings.Contains(method, "/") || strings.Contains(method, "."):
		v.add(ArgRule, "$.with.method", "method %q must be the method's name alone, such as GetOrder; its service goes in service", method)
		return nil
	case strings.Contains(svc, "/"):
		v.add(ArgRule, "$.with.service", "service %q must be the fully qualified service name alone, such as orders.v1.Orders; the method goes in method", svc)
		return nil
	case nameProblem(svc) != "":
		v.add(ArgRule, "$.with.service", "service %q %s", svc, nameProblem(svc))
		return nil
	case strings.TrimSpace(method) == "":
		v.add(ArgRule, "$.with.method", "method is empty; give the name of a method of service %s", svc)
		return nil
	}
	sd := d.schema.services[svc]
	if sd == nil {
		v.add(DeclareRule, "$.with.service", "service %s isn't defined by the protos the grpc driver's policy names (%s)", svc, d.schema.serviceNames())
		return nil
	}
	md := sd.Methods().ByName(protoreflect.Name(method))
	if md == nil {
		v.add(DeclareRule, "$.with.method", "service %s has no method %s (it has %s)", svc, method, methodNames(sd))
		return nil
	}
	return md
}

func streams(md protoreflect.MethodDescriptor) string {
	switch {
	case md.IsStreamingClient() && md.IsStreamingServer():
		return "bidirectional streaming"
	case md.IsStreamingClient():
		return "client streaming"
	case md.IsStreamingServer():
		return "server streaming"
	}
	return "unary"
}

func (v *validation) checkMessages(d *Driver, args map[string]any, md protoreflect.MethodDescriptor) {
	name := string(md.Parent().FullName()) + "/" + string(md.Name())
	_, hasOne := args["message"]
	list, hasMany := args["messages"]
	if md.IsStreamingClient() {
		if hasOne {
			v.add(ArgRule, "$.with.message", "%s is %s, so it takes messages, a list of the messages to send, not message", name, streams(md))
		}
		if !hasMany {
			v.add(ArgRule, "$.with.messages", "%s is %s, so it needs messages, a list of the messages to send in order ([] sends none)", name, streams(md))
		}
		items, _ := list.([]any)
		for i, m := range items {
			v.checkMessage(d, fmt.Sprintf("$.with.messages[%d]", i), m, md.Input())
		}
	} else {
		if hasMany {
			v.add(ArgRule, "$.with.messages", "%s is %s, so it takes message, the one message to send, not messages", name, streams(md))
		}
		if hasOne {
			v.checkMessage(d, "$.with.message", args["message"], md.Input())
		}
	}
	if _, has := args[maxResponsesArg]; has && !md.IsStreamingServer() {
		v.add(ArgRule, "$.with."+maxResponsesArg, "%s is %s, so it answers once and takes no %s", name, streams(md), maxResponsesArg)
	}
}

func (v *validation) checkMessage(d *Driver, at string, m any, desc protoreflect.MessageDescriptor) {
	obj, isObject := m.(map[string]any)
	if !isObject {
		return
	}
	filled := placeholders(obj, desc)
	if _, err := toMessage(filled, desc, d.schema.types); err != nil {
		v.add(ArgRule, at, "%s isn't a %s as protojson reads it: %v", strings.TrimPrefix(at, "$."), desc.FullName(), err)
	}
}

func (v *validation) checkMetadata(args map[string]any) {
	m, _ := args["metadata"].(map[string]any)
	for _, key := range sortedKeys(m) {
		if refs.Has(key) {
			v.add(ArgRule, "$.with.metadata", "metadata key %q holds ${...}; a key is written as it is sent", key)
			continue
		}
		if rule, why := metadataKeyProblem(key); rule != "" {
			v.add(rule, "$.with.metadata", "metadata key %q can't be set by a specification: %s", key, why)
			continue
		}
		s, _ := m[key].(string)
		if refs.Has(s) {
			continue
		}
		if why := metadataValueProblem(key, s); why != "" {
			v.add(ArgRule, "$.with.metadata", "%s", why)
		}
	}
}

func (v *validation) entry(p protocol.ValidateParams, e *entry, fallback string) {
	v.r.Kind = e.Kind
	targets := append([]string(nil), e.reported(fallback)...)
	v.r.Targets = targets
	if e.Kind == protocol.KindAct {
		v.r.Destructive = e.Destructive
		v.r.FixedTarget = !runScoped(v.r.Refs)
		if e.Destructive {
			v.r.ExactTargets = append([]string(nil), targets...)
		}
		return
	}
	v.r.ExactTargets = append([]string(nil), targets...)
	if !checksState(p.Expect) {
		no := false
		v.r.StateCheck = &no
	}
}

func runScoped(names []string) bool {
	for _, n := range names {
		if n == runIDRef || savedNameRE.MatchString(n) {
			return true
		}
	}
	return false
}

type claim struct {
	matcher string
	path    string
	value   any
}

func claims(expect any) []claim {
	var out []claim
	e, _ := expect.(map[string]any)
	for _, matcher := range sortedKeys(e) {
		switch x := e[matcher].(type) {
		case map[string]any:
			for _, path := range sortedKeys(x) {
				out = append(out, claim{matcher: matcher, path: canonical(path), value: x[path]})
			}
		case []any:
			for _, el := range x {
				if s, ok := el.(string); ok {
					out = append(out, claim{matcher: matcher, path: canonical(s)})
				}
			}
		case string:
			out = append(out, claim{matcher: matcher, path: canonical(x)})
		}
	}
	return out
}

func canonical(p string) string {
	c, err := jsonpath.Canonical(p)
	if err != nil {
		return p
	}
	return c
}

func under(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+".") || strings.HasPrefix(p, root+"[")
}

func expectedCode(expect any) (codes.Code, string, bool) {
	for _, c := range claims(expect) {
		if c.matcher != "equal" {
			continue
		}
		switch c.path {
		case codePath:
			s, _ := c.value.(string)
			if code, ok := codeByName[s]; ok {
				return code, s, true
			}
			return 0, fmt.Sprint(c.value), false
		case codeNumberPath:
			n, ok := c.value.(json.Number)
			if i, err := n.Int64(); ok && err == nil && i >= 0 && i <= 16 {
				return codes.Code(i), codeName(codes.Code(i)), true
			}
			return 0, fmt.Sprint(c.value), false
		}
	}
	return 0, "", false
}

func hasCodeClaim(expect any) bool {
	for _, c := range claims(expect) {
		if c.matcher == "equal" && (c.path == codePath || c.path == codeNumberPath) {
			return true
		}
	}
	return false
}

func checksState(expect any) bool {
	code, _, ok := expectedCode(expect)
	if !ok {
		return false
	}
	switch code {
	case codes.OK, codes.NotFound, codes.AlreadyExists, codes.FailedPrecondition:
		return true
	}
	return false
}

func (v *validation) checkExpect(p protocol.ValidateParams, md protoreflect.MethodDescriptor) {
	cs := claims(p.Expect)
	code, shown, valid := expectedCode(p.Expect)
	switch {
	case !hasCodeClaim(p.Expect):
		v.add("EXE-03", "$.expect.equal", "expect.equal[%q] is required: a gRPC call reports failure in its status, so the rest of a fact can't tell a failed call from one that worked; expect a canonical code, such as OK or NOT_FOUND", codePath)
	case !valid:
		v.add("EXE-03", "$.expect.equal", "%s isn't a gRPC status code; write a canonical name, such as OK, NOT_FOUND or UNAUTHENTICATED, or a code_number from 0 to 16", shown)
	}
	if p.Variant != "" {
		switch {
		case p.Setup:
			v.add("AUTH-06", "$.variant", "a credential variant is for negative tests, not setup")
		case !valid || (code != codes.Unauthenticated && code != codes.PermissionDenied):
			v.add("AUTH-06", "$.expect.equal", "a call with credential variant %q must expect UNAUTHENTICATED or PERMISSION_DENIED in expect.equal[%q]", p.Variant, codePath)
		}
	}
	if valid && code == codes.OK && !p.Setup {
		other := false
		for _, c := range cs {
			if c.path != codePath && c.path != codeNumberPath && c.path != "$.message" {
				other = true
			}
		}
		if !other {
			v.add("EXE-03", "$.expect", "a verification step expecting OK must also assert what the call answered, such as a field of %s or %s, a header or a trailer; for an empty answer, assert equal: { %s: {} }", responsePath, responsesPath, responsePath)
		}
	}
	args, _ := p.Args.(map[string]any)
	timing, _ := args[timingArg].(bool)
	check := func(at, path string) {
		switch {
		case !timing && under(path, durationPath):
			v.add("EXE-03", at, "%s is in the fact only when the call sets %s: true", path, timingArg)
		case md != nil && !md.IsStreamingServer() && (under(path, responsesPath) || under(path, countPath) || under(path, overflowPath) || under(path, overflowWhy)):
			v.add(ArgRule, at, "%s is in the fact only for a method that streams its answers; %s/%s answers once, in %s", path, md.Parent().FullName(), md.Name(), responsePath)
		case md != nil && md.IsStreamingServer() && under(path, responsePath):
			v.add(ArgRule, at, "%s is in the fact only for a method that answers once; %s/%s streams its answers, in %s", path, md.Parent().FullName(), md.Name(), responsesPath)
		}
		v.metadataCase(at, path)
	}
	seen := map[string]bool{}
	for _, c := range cs {
		if !seen[c.path] {
			seen[c.path] = true
			check("$.expect", c.path)
		}
	}
	for _, name := range sortedKeys(p.Save) {
		check("$.save."+name, canonical(p.Save[name]))
	}
}

func (v *validation) metadataCase(at, path string) {
	segs, err := jsonpath.ParseQuery(path)
	if err != nil || len(segs) < 2 || segs[0].IsIndex || segs[1].IsIndex || segs[1].Wildcard || segs[1].Filter != nil {
		return
	}
	root := jsonpath.String(segs[:1])
	if root != headersPath && root != trailersPath {
		return
	}
	if lower := strings.ToLower(segs[1].Name); lower != segs[1].Name {
		name := segs[1].Name
		segs[1].Name = lower
		v.add(ArgRule, at, "%s names metadata key %q with capital letters; gRPC metadata keys are lower case, so write %s", path, name, jsonpath.String(segs))
	}
}

const fillRefusal = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, or a browser.fill value"

var fillRE = regexp.MustCompile(`^fill\([0-9]+\)$`)

func refuseFill(add func(rule, path, format string, args ...any), at string, value any, place string) {
	switch x := value.(type) {
	case string:
		for _, n := range refs.NamesIn(x) {
			if fillRE.MatchString(n) {
				add("HTTP-02", at, fillRefusal, n, place)
			}
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			refuseFill(add, jsonpath.Child(at, k), k, place)
			refuseFill(add, jsonpath.Child(at, k), x[k], place)
		}
	case []any:
		for i, e := range x {
			refuseFill(add, fmt.Sprintf("%s[%d]", at, i), e, place)
		}
	}
}
