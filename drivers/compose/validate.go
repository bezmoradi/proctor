package compose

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
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	exitCodePath = "$.exit_code"
	runIDRef     = "run.id"
)

var (
	varName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	savedName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindAct, Problems: []protocol.Problem{}, Refs: []string{}}}
	no := false
	switch p.Op {
	case OpRun, OpStart:
	case OpOutput:
		v.r.Kind, v.r.StateCheck = protocol.KindObserve, &no
		return v.r, nil
	case OpSignal:
		return v.r, nil
	default:
		v.add("EXE-01", "$.do", "the compose driver has no operation %q; it has %s", p.Op, strings.Join(operations, ", "))
		return v.r, nil
	}
	refs.RefuseFill(v.add, "$.with", p.Args, "a compose step")
	args, isObject := p.Args.(map[string]any)
	if !isObject {
		v.add(argsRule, "$.with", "with must be an object with job, and optionally args and stdin")
		return v.r, nil
	}
	name, isText := args["job"].(string)
	j := d.jobs[name]
	switch {
	case !isText:
		v.add(argsRule, "$.with.job", "job must be the name of a job the policy declares, not %s", show(args["job"]))
		return v.r, nil
	case refs.Has(name):
		v.add(argsRule, "$.with.job", "job %q must be written as declared; it can't hold ${...}", name)
		return v.r, nil
	case j == nil:
		v.add(argsRule, "$.with.job", "job %q isn't declared in the compose driver's policy (it declares %s); only declared jobs run", name, strings.Join(slices.Sorted(maps.Keys(d.jobs)), ", "))
		return v.r, nil
	}
	v.r.Uses = []string{entryKey(name)}
	if p.Op == OpStart {
		if !j.Start {
			v.add(processRule, "$.with.job", "job %s isn't declared with start: true, so a step can only run it, with the %s operation; add start: true to the job in the compose driver's policy to let a step start it and work with it while it runs", name, OpRun)
			return v.r, nil
		}
		v.r.Uses = append(v.r.Uses, startKey(name))
	} else if j.limit > 0 {
		v.r.TimeoutMS, v.r.TimeoutFrom = j.limit.Milliseconds(), fmt.Sprintf("job %s's timeout", name)
	}
	extra := v.checkExtra(args, j)
	v.checkStdin(args)
	v.r.Refs = refs.NamesIn(args)
	v.r.Targets = append([]string(nil), j.Targets...)
	v.r.Destructive = j.Destructive
	v.r.FixedTarget = !runScoped(v.r.Refs)
	if j.Destructive {
		v.r.ExactTargets = exactTargets(j, extra)
	}
	if p.Op == OpStart {
		v.r.StateCheck = &no
		return v.r, nil
	}
	v.checkExpect(p)
	return v.r, nil
}

func exactTargets(j *job, extra []string) []string {
	out := make([]string, 0, len(j.Targets))
	for _, t := range j.Targets {
		if len(extra) == 0 {
			out = append(out, t)
			continue
		}
		out = append(out, t+"/"+strings.Join(extra, "/"))
	}
	return out
}

func (v *validation) checkExtra(args map[string]any, j *job) []string {
	raw, has := args["args"]
	if !has {
		return nil
	}
	list, isList := raw.([]any)
	switch {
	case !isList:
		v.add(argsRule, "$.with.args", "args must be a list of texts, not %s", show(raw))
		return nil
	case len(list) == 0:
		return nil
	case j.ExtraArgs == 0:
		v.add(argsRule, "$.with.args", "job %s takes no arguments from a step (extra_args is 0); its fixed args are %s", j.Name, show(j.Args))
		return nil
	case len(list) > j.ExtraArgs:
		v.add(argsRule, "$.with.args", "job %s takes at most %s from a step (extra_args), not %d", j.Name, plural.Count(j.ExtraArgs, "argument"), len(list))
		return nil
	}
	var out []string
	for i, e := range list {
		at := fmt.Sprintf("$.with.args[%d]", i)
		a, isText := e.(string)
		if !isText {
			v.add(argsRule, at, "an argument must be text, not %s", show(e))
			continue
		}
		if badText(a) {
			v.add(argsRule, at, "an argument can't hold a NUL or a control character other than tab, line feed and carriage return")
		}
		v.refs(at, a)
		out = append(out, a)
	}
	return out
}

func (v *validation) checkStdin(args map[string]any) {
	raw, has := args["stdin"]
	if !has {
		return
	}
	s, isText := raw.(string)
	switch {
	case !isText:
		v.add(argsRule, "$.with.stdin", "stdin must be text, not %s", show(raw))
	case len(s) > stdinLimit:
		v.add(argsRule, "$.with.stdin", "stdin holds %d bytes; at most %d are allowed", len(s), stdinLimit)
	case strings.ContainsRune(s, 0):
		v.add(argsRule, "$.with.stdin", "stdin can't hold a NUL character")
	default:
		v.refs("$.with.stdin", s)
	}
}

func (v *validation) refs(at, s string) {
	names, err := refs.Names(s)
	if err != nil {
		v.add(argsRule, at, "%v", err)
		return
	}
	for _, n := range names {
		switch {
		case refs.IsSecret(n):
			v.add(argsRule, at, "${%s} can't be passed to a job; a job's secrets come from its service's environment in the Compose files", n)
		case refs.IsFill(n):
		case n != runIDRef && !varName.MatchString(n) && !refs.Computed(n):
			v.add(argsRule, at, "unsupported reference ${%s}: supported are ${run.id}, ${<identity>.<value>} and ${name} for values saved by earlier steps", n)
		}
	}
}

func runScoped(names []string) bool {
	for _, n := range names {
		if refs.RunScoped(n) || savedName.MatchString(n) {
			return true
		}
	}
	return false
}

func (v *validation) checkExpect(p protocol.ValidateParams) {
	no := false
	v.r.StateCheck = &no
	ex, _ := p.Expect.(map[string]any)
	equal, _ := ex["equal"].(map[string]any)
	var code any
	has := false
	for k, val := range equal {
		if canonical(k) == exitCodePath {
			code, has = val, true
		}
	}
	n, isNumber := code.(json.Number)
	value, err := n.Int64()
	switch {
	case !has:
		v.add(argsRule, "$.expect.equal", "expect.equal[%q] is required: a compose step must say which exit code it expects", exitCodePath)
	case !isNumber || err != nil || value < 0 || value > 255:
		v.add(argsRule, "$.expect.equal", "%s must be an exit code, 0 to 255, not %s", exitCodePath, show(code))
	}
}

func canonical(p string) string {
	c, err := jsonpath.Canonical(p)
	if err != nil {
		return p
	}
	return c
}
