package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	runIDRef    = "run.id"
	isErrorPath = "$.is_error"
	errorPath   = "$.error"
	statusPath  = "$.status"
	headersPath = "$.headers"
)

var (
	savedNameRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	versionRE    = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	headerNameRE = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
)

var ownHeaders = map[string]string{
	"authorization":        "the step's identity sets it",
	"proxy-authorization":  "the driver uses no proxy",
	"cookie":               "an MCP session is kept by Mcp-Session-Id, not cookies",
	"mcp-session-id":       "the driver sends the session id the server gave",
	"mcp-protocol-version": "the driver sends the version initialize agreed",
	"content-type":         "the driver sends application/json",
	"accept":               "the driver accepts application/json and text/event-stream, as the transport requires",
	"host":                 "the host comes from base_url",
	"user-agent":           "set user_agent in the binding",
	"content-length":       "the HTTP client sets it",
	"transfer-encoding":    "the HTTP client sets it",
	"connection":           "the HTTP client sets it",
	"last-event-id":        "the driver doesn't resume event streams",
}

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindObserve, Problems: []protocol.Problem{}, Refs: []string{}}}
	var argsSchema any
	switch p.Op {
	case OpConnect:
		argsSchema = ConnectArgs
	case OpListTools, OpListResources, OpListPrompts:
		argsSchema = ListArgs
	case OpReadResource:
		argsSchema = ReadResourceArgs
	case OpCallTool:
		argsSchema = CallToolArgs
	case OpRequest:
		argsSchema = RequestArgs
	default:
		v.add("EXE-01", "$.do", "the mcp driver has no operation %q; it has %s", p.Op, strings.Join([]string{OpConnect, OpListTools, OpListResources, OpListPrompts, OpReadResource, OpCallTool, OpRequest}, ", "))
		return v.r, nil
	}
	v.r.Refs = refs.NamesIn(p.Args)
	refuseFill(v.add, "$.with", p.Args, "an MCP step")
	args, _ := p.Args.(map[string]any)
	if p.Op == OpConnect {
		v.r.Kind = protocol.KindAct
	}
	if len(schema.Check(argsSchema, p.Args, schema.AllowRefs)) > 0 {
		return v.r, nil
	}
	switch p.Op {
	case OpConnect:
		v.connect(args)
	case OpListTools:
		v.read(p, "tools")
	case OpListResources, OpReadResource:
		v.read(p, "resources")
		if uri, _ := args["uri"].(string); p.Op == OpReadResource && strings.TrimSpace(uri) == "" {
			v.add(ArgRule, "$.with.uri", "uri is empty; give the URI of the resource to read, as resources/list names it")
		}
	case OpListPrompts:
		v.read(p, "prompts")
	case OpCallTool:
		d.checkCallTool(v, p, args)
	case OpRequest:
		d.checkRequest(v, p, args)
	}
	v.headerPaths(p)
	return v.r, nil
}

func (v *validation) headerPaths(p protocol.ValidateParams) {
	seen := map[string]bool{}
	var paths []string
	for _, claims := range expectations(p.Expect) {
		for _, c := range claims {
			if !seen[c.path] {
				seen[c.path] = true
				paths = append(paths, c.path)
			}
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		v.headerPath("$.expect", path)
	}
	for _, name := range sortedKeys(p.Save) {
		v.headerPath("$.save."+name, p.Save[name])
	}
}

func (v *validation) headerPath(at, path string) {
	segs, err := jsonpath.ParseQuery(path)
	if err != nil || len(segs) < 2 || jsonpath.String(segs[:1]) != headersPath || segs[1].IsIndex || segs[1].Wildcard || segs[1].Filter != nil {
		return
	}
	lower := strings.ToLower(segs[1].Name)
	switch {
	case lower == sessionHeader:
		v.add(HeaderRule, at, "%s names header %q, which the fact never holds, since the driver keeps the session id out of the report; claim $.session instead, true when the server gave a session id", path, segs[1].Name)
	case segs[1].Name != lower:
		name := segs[1].Name
		segs[1].Name = lower
		v.add(HeaderRule, at, "%s names header %q with capital letters; the driver reports header names in lower case, so write %s", path, name, jsonpath.String(segs))
	}
}

func (v *validation) connect(args map[string]any) {
	v.r.NoStateChange = true
	v.r.Targets = []string{"session"}
	path, _ := args["path"].(string)
	if err := checkPath(refs.Template(path, "x")); err != nil {
		v.add(ArgRule, "$.with.path", "%v", err)
	}
	if ver, ok := args["protocol_version"].(string); ok {
		switch {
		case refs.Has(ver):
			v.add(ArgRule, "$.with.protocol_version", "protocol_version must be written as a value, such as %s, not through ${...}", DefaultVersion)
		case !versionRE.MatchString(ver):
			v.add(ArgRule, "$.with.protocol_version", "protocol_version %q isn't a protocol version; MCP names each as a date, such as %s", ver, DefaultVersion)
		}
	}
	headers, _ := args["headers"].(map[string]any)
	seen := map[string]string{}
	for _, name := range sortedKeys(headers) {
		lower := strings.ToLower(name)
		switch {
		case refs.Has(name) || !headerNameRE.MatchString(name):
			v.add(ArgRule, "$.with.headers", "header name %q isn't a valid HTTP header name", name)
		case ownHeaders[lower] != "":
			v.add(ArgRule, "$.with.headers", "headers can't set %s: %s", name, ownHeaders[lower])
		case seen[lower] != "":
			v.add(ArgRule, "$.with.headers", "headers sets %s and %s, the same header (header names ignore case); give it once", seen[lower], name)
		}
		seen[lower] = name
		if s, _ := headers[name].(string); !refs.Has(s) && hasControl(s) {
			v.add(ArgRule, "$.with.headers", "header %s holds a line break or control character", name)
		}
	}
}

func (v *validation) read(p protocol.ValidateParams, target string) {
	v.r.Kind = protocol.KindObserve
	v.r.Targets = []string{target}
	v.r.ExactTargets = []string{target}
	if expectsFailure(p.Expect) {
		no := false
		v.r.StateCheck = &no
	}
}

func (d *Driver) checkCallTool(v *validation, p protocol.ValidateParams, args map[string]any) {
	name, _ := args["name"].(string)
	written := refs.Template(name, "{}")
	e := d.policy.Tools[written]
	switch {
	case strings.TrimSpace(name) == "":
		v.add(ArgRule, "$.with.name", "name is empty; give the name of a tool the policy declares")
		return
	case e == nil && written != name:
		v.add(DeclareRule, "$.with.name", "tool %q, %q with each ${...} written as {}, isn't declared in the mcp driver's policy (%s); only declared tools are called", name, written, declared(d.policy.Tools))
		return
	case e == nil:
		v.add(DeclareRule, "$.with.name", "tool %q isn't declared in the mcp driver's policy (%s); only declared tools are called", name, declared(d.policy.Tools))
		return
	}
	v.r.Uses = []string{toolKey(written)}
	v.entry(p, e, "tool/"+written)
	if !expectsOutcome(p.Expect) {
		v.add("EXE-03", "$.expect", "expect.equal[%q] is required, or %s in absent, a claim on %s, or an expect.equal[%q] other than 200: a tool reports its own failure in the result, with isError, so the rest of a fact can't tell a failed call from one that worked", isErrorPath, isErrorPath, errorPath, statusPath)
	}
}

func (d *Driver) checkRequest(v *validation, p protocol.ValidateParams, args map[string]any) {
	method, _ := args["method"].(string)
	switch {
	case refs.Has(method):
		v.add(ArgRule, "$.with.method", "method must be written as a value, not through ${...}, since it decides whether the step reads or acts")
		return
	case strings.TrimSpace(method) == "":
		v.add(ArgRule, "$.with.method", "method is empty; give a JSON-RPC method, such as prompts/get")
		return
	case ownMethod(method) != "":
		v.add(ArgRule, "$.with.method", "mcp.request can't send %s: %s", method, ownMethod(method))
		return
	}
	if target, isRead := readMethods[method]; isRead {
		v.r.Kind = protocol.KindObserve
		if target == "" {
			no := false
			v.r.StateCheck = &no
			return
		}
		v.read(p, target)
		return
	}
	e := d.policy.Methods[method]
	if e == nil {
		v.add(DeclareRule, "$.with.method", "method %s isn't a read the driver knows (%s), and the mcp driver's policy doesn't declare it under methods (%s); declare it with its kind and targets", method, readMethodNames(), declared(d.policy.Methods))
		return
	}
	v.r.Uses = []string{methodKey(method)}
	v.entry(p, e, "method/"+method)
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
	if expectsFailure(p.Expect) {
		no := false
		v.r.StateCheck = &no
	}
}

func declared(m map[string]*entry) string {
	if len(m) == 0 {
		return "it declares none"
	}
	return "it declares " + strings.Join(sortedKeys(m), ", ")
}

func checkPath(p string) error {
	switch {
	case !strings.HasPrefix(p, "/"):
		return fmt.Errorf("path %q must start with /", p)
	case strings.HasPrefix(p, "//"):
		return fmt.Errorf("path %q can't start with //", p)
	case strings.ContainsAny(p, "?#\\ "):
		return fmt.Errorf("path %q can't hold ?, #, \\ or a space", p)
	case hasControl(p):
		return fmt.Errorf("path %q holds a control character", p)
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("path %q has a . or .. segment", p)
		}
	}
	return nil
}

func runScoped(names []string) bool {
	for _, n := range names {
		if n == runIDRef || savedNameRE.MatchString(n) {
			return true
		}
	}
	return false
}

func expectations(expect any) map[string][]claim {
	out := map[string][]claim{}
	e, _ := expect.(map[string]any)
	for matcher, raw := range e {
		switch x := raw.(type) {
		case map[string]any:
			for path, val := range x {
				out[matcher] = append(out[matcher], claim{path: canonical(path), value: val})
			}
		case []any:
			for _, el := range x {
				if s, ok := el.(string); ok {
					out[matcher] = append(out[matcher], claim{path: canonical(s)})
				}
			}
		case string:
			out[matcher] = append(out[matcher], claim{path: canonical(x)})
		}
	}
	return out
}

type claim struct {
	path  string
	value any
}

func underError(path string) bool {
	return path == errorPath || strings.HasPrefix(path, errorPath+".") || strings.HasPrefix(path, errorPath+"[")
}

func expectsOutcome(expect any) bool {
	for matcher, claims := range expectations(expect) {
		for _, c := range claims {
			switch {
			case (matcher == "equal" || matcher == "absent") && c.path == isErrorPath:
				return true
			case matcher == "equal" && c.path == statusPath:
				if n, ok := c.value.(json.Number); ok && n.String() != "200" {
					return true
				}
			case matcher == "absent" || matcher == "never":
			case underError(c.path) && !(matcher == "equal" && c.path == errorPath && c.value == nil):
				return true
			}
		}
	}
	return false
}

func expectsFailure(expect any) bool {
	for matcher, claims := range expectations(expect) {
		for _, c := range claims {
			switch {
			case matcher == "absent" && c.path == isErrorPath:
				return true
			case matcher == "absent" || matcher == "never":
			case matcher == "equal" && c.path == isErrorPath:
				if b, ok := c.value.(bool); ok && b {
					return true
				}
			case matcher == "equal" && c.path == statusPath:
				if n, ok := c.value.(json.Number); !ok || n.String() != "200" {
					return true
				}
			case underError(c.path) && !(matcher == "equal" && c.path == errorPath && c.value == nil):
				return true
			}
		}
	}
	return false
}

func canonical(p string) string {
	c, err := jsonpath.Canonical(p)
	if err != nil {
		return p
	}
	return c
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
