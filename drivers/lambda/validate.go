package lambda

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	runIDRef   = "run.id"
	statusPath = "$.status"
)

var (
	savedNameRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	headerNameRE = regexp.MustCompile("^[a-z0-9!#$%&'*+.^_`|~-]+$")
)

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindAct, Problems: []protocol.Problem{}, Refs: []string{}}}
	argsSchema := InvokeArgs
	switch p.Op {
	case OpInvoke:
	case OpURL:
		argsSchema = URLArgs
	default:
		v.add("EXE-01", "$.do", "the lambda driver has no operation %q; it has %s and %s", p.Op, OpInvoke, OpURL)
		return v.r, nil
	}
	v.r.Refs = refs.NamesIn(p.Args)
	refuseFill(v.add, "$.with", p.Args, "a Lambda step")
	args, isObject := p.Args.(map[string]any)
	if !isObject {
		v.add("EXE-01", "$.with", "with must be an object that names the function")
		return v.r, nil
	}
	method, _ := args["method"].(string)
	if p.Op == OpURL && observes(method) {
		v.r.Kind = protocol.KindObserve
	}
	if len(schema.Check(argsSchema, args, schema.AllowRefs)) > 0 {
		return v.r, nil
	}
	alias, f := d.function(v, args)
	if f == nil {
		return v.r, nil
	}
	v.r.Uses = []string{entryPrefix + alias}
	if f.timeout > 0 {
		v.r.TimeoutMS = (f.timeout + AnswerMargin).Milliseconds()
		v.r.TimeoutFrom = fmt.Sprintf("function %s's timeout of %s plus %s for its answer", alias, f.timeout, AnswerMargin)
	}
	if p.Op == OpInvoke {
		target := targetPrefix + alias
		v.r.Targets, v.r.ExactTargets, v.r.FixedTarget = []string{target}, []string{target}, true
		return v.r, nil
	}
	v.url(p, args, alias, f, method)
	return v.r, nil
}

func (d *Driver) function(v *validation, args map[string]any) (string, *function) {
	alias, _ := args["function"].(string)
	switch {
	case refs.Has(alias):
		v.add(ArgRule, "$.with.function", "function must name a function alias from the policy literally, not through ${...}")
	case d.policy.Functions[alias] == nil:
		v.add(FunctionRule, "$.with.function", "function %q isn't an alias in the lambda driver's policy in proctor.yaml (aliases: %s)", alias, strings.Join(d.aliases, ", "))
	default:
		return alias, d.policy.Functions[alias]
	}
	return "", nil
}

func (v *validation) url(p protocol.ValidateParams, args map[string]any, alias string, f *function, method string) {
	if !f.URL {
		v.add(URLRule, "$.with.function", "function %s has no Function URL in the policy, so lambda.url can't call it; add url: true to functions.%s, or use lambda.invoke with the event it takes", alias, alias)
	}
	path, _ := args["path"].(string)
	if refs.Has(method) {
		v.add(ArgRule, "$.with.method", "method must be written as a value, not a reference, since it decides whether the step reads or acts")
	}
	if err := checkPath(refs.Template(path, "x")); err != nil {
		v.add(ArgRule, "$.with.path", "%v", err)
	}
	headers, _ := args["headers"].(map[string]any)
	for _, k := range sortedKeys(headers) {
		if refs.Has(k) || !headerNameRE.MatchString(k) {
			v.add(ArgRule, "$.with.headers", "header name %q must be written in lower case, as a Function URL event holds header names, with letters, digits and !#$%%&'*+.^_`|~-", k)
		}
	}
	if _, set := headers[authorization]; set && p.Identity != "" {
		v.add(ArgRule, "$.with.headers", "headers sets authorization, which the step's identity %q also sets; drop one of them", p.Identity)
	}
	_, hasBody := args["body"]
	_, hasText := args["body_text"]
	switch {
	case hasBody && hasText:
		v.add(ArgRule, "$.with", "give at most one of body (JSON) and body_text")
	case (hasBody || hasText) && !sendsBody(method):
		v.add(ArgRule, "$.with", "a %s sends no body; leave out body and body_text, or use another method", methodOr(method))
	}
	code, hasStatus, validStatus := expectedStatus(p.Expect)
	switch {
	case !hasStatus:
		v.add("EXE-03", "$.expect.equal", "expect.equal[%q] is required: a lambda.url step checks the status the function answered, as an http step does", statusPath)
	case !validStatus:
		v.add("EXE-03", "$.expect.equal", "status %s is not an HTTP status", show(expectedRaw(p.Expect)))
	}
	exact := targetPrefix + alias + path
	v.r.Targets = []string{refs.Template(exact, "{}")}
	v.r.ExactTargets = []string{exact}
	names, _ := refs.Names(path)
	v.r.FixedTarget = !runScoped(names)
	if v.r.Kind == protocol.KindAct {
		v.r.Destructive = destructive(method)
		return
	}
	if method == http.MethodOptions || !validStatus || !checksState(code) {
		no := false
		v.r.StateCheck = &no
	}
	if len(f.Shows) > 0 {
		v.r.ShowsEntries = map[string]string{}
		for _, s := range f.Shows {
			v.r.Shows = append(v.r.Shows, targetPrefix+s)
			v.r.ShowsEntries[targetPrefix+s] = entryPrefix + alias
		}
	}
}

func methodOr(method string) string {
	if method == "" {
		return http.MethodGet
	}
	return method
}

func expectedStatus(expect any) (int, bool, bool) {
	e, _ := expect.(map[string]any)
	equal, _ := e["equal"].(map[string]any)
	raw, has := equal[statusPath]
	n, isNumber := raw.(json.Number)
	if !isNumber {
		return 0, has, false
	}
	code, err := strconv.Atoi(n.String())
	return code, has, err == nil && code >= 100 && code <= 599
}

func checksState(code int) bool {
	switch code {
	case 404, 409, 410, 412, 423:
		return true
	}
	return code >= 200 && code < 400
}

func runScoped(names []string) bool {
	for _, n := range names {
		if n == runIDRef || savedNameRE.MatchString(n) {
			return true
		}
	}
	return false
}

func expectedRaw(expect any) any {
	e, _ := expect.(map[string]any)
	equal, _ := e["equal"].(map[string]any)
	return equal[statusPath]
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
