package main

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
	"github.com/bezmoradi/proctor/protocol/pattern"
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/drivers/cli/terminal"
)

const exitCodePath = "$.exit_code"

var (
	varName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	savedName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

const runIDRef = "run.id"

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindObserve, Problems: []protocol.Problem{}, Refs: []string{}}}
	if slices.Contains(operations, p.Op) {
		refs.RefuseFill(v.add, "$.with", p.Args, "a cli step")
	}
	switch p.Op {
	case opRun, opStart:
	case opOutput, opScreen:
		yes := true
		v.r.StateCheck = &yes
		if p.Op == opOutput {
			v.checkUsage(d, p)
		}
		return v.r, nil
	case opSignal:
		v.r.Kind = protocol.KindAct
		v.checkSignal(d, p.Args)
		return v.r, nil
	case opResize:
		v.r.Kind = protocol.KindAct
		return v.r, nil
	case opRPC:
		v.r.Kind = protocol.KindAct
		v.checkRPCCall(p.Args)
		return v.r, nil
	case opMessages:
		yes := true
		v.r.StateCheck = &yes
		v.checkMessagesRead(p.Args)
		return v.r, nil
	case opStdin:
		v.r.Kind = protocol.KindAct
		v.checkStdinWrite(p.Args)
		return v.r, nil
	default:
		v.add("EXE-01", "$.do", "the cli driver has no operation %q; it has %s", p.Op, strings.Join(operations, ", "))
		return v.r, nil
	}
	args, isObject := p.Args.(map[string]any)
	if !isObject {
		v.add(argsRule, "$.with", "with must be an object with command, and optionally args, env and stdin")
		return v.r, nil
	}
	name, isText := args["command"].(string)
	c := d.commands[name]
	switch {
	case !isText:
		v.add(argsRule, "$.with.command", "command must be the name of a command the policy declares, not %s", show(args["command"]))
		return v.r, nil
	case refs.Has(name):
		v.add(argsRule, "$.with.command", "command %q must be written as declared; it can't hold ${...}", name)
		return v.r, nil
	case c == nil:
		v.add(argsRule, "$.with.command", "command %q isn't declared in the cli driver's policy (it declares %s); only declared commands run", name, strings.Join(slices.Sorted(maps.Keys(d.commands)), ", "))
		return v.r, nil
	}
	v.r.Kind = c.Kind
	v.r.Uses = []string{entryKey(name)}
	v.checkTerminal(args, c, p.Op)
	v.checkRPCStart(args, c, p.Op)
	v.checkClose(args, c)
	if p.Op == opStart {
		if !c.Start {
			v.add(processRule, "$.with.command", "command %s isn't declared with start: true, so a step can only run it with cli.run; add start: true to the command in the cli driver's policy to let a step start it and work with it while it runs", name)
			return v.r, nil
		}
		v.r.Uses = append(v.r.Uses, startKey(name))
	} else if c.limit > 0 {
		v.r.TimeoutMS, v.r.TimeoutFrom = c.limit.Milliseconds(), c.timeoutFrom()
	}
	extra := v.checkExtra(args, c)
	if c.Kind == protocol.KindObserve && d.repo != nil && d.target == nil && len(v.r.Problems) == 0 {
		v.checkArgFiles(d.repo, c, extra)
	}
	env := v.checkEnv(args, c)
	if c.Kind == protocol.KindObserve && d.repo != nil && d.target == nil && len(v.r.Problems) == 0 && len(env) > 0 {
		if err := d.repo.checkEnvFiles(c, env); err != nil {
			v.add(locationRule, "$.with.env", "%s", strings.TrimSuffix(err.Error(), " ("+locationRule+")"))
		}
	}
	v.checkStdin(args)
	v.r.Refs = refs.NamesIn(args)
	v.r.Targets = append([]string(nil), c.reported()...)
	if c.Kind == protocol.KindAct {
		v.r.Destructive = c.Destructive
		v.r.FixedTarget = !runScoped(v.r.Refs)
		if c.Destructive {
			v.r.ExactTargets = exactTargets(c, extra)
		}
	} else {
		v.r.ExactTargets = exactTargets(c, extra)
		if p.Setup {
			v.add("FIX-03", "$.do", "command %s observes, so it's a verification step; setup goes through an act command or the application, so move this read into a scenario's steps", name)
		}
	}
	if p.Op == opStart {
		no := false
		v.r.StateCheck = &no
		return v.r, nil
	}
	v.checkExpect(p, c)
	v.checkUsage(d, p)
	return v.r, nil
}

var usagePaths = []string{"$.cpu_user_ms", "$.cpu_system_ms", "$.max_rss_kib"}

func usagePath(path string) (string, bool) {
	p := canonical(path)
	for _, u := range usagePaths {
		if p == u || strings.HasPrefix(p, u+".") || strings.HasPrefix(p, u+"[") {
			return u, true
		}
	}
	return "", false
}

func (d *driver) unmeasured() string {
	switch {
	case !canMeasure:
		return "the driver measures what a program used only on Linux and macOS"
	case d.target != nil:
		return "the program runs in the binding's container, where the driver doesn't wait on it but asks Docker's API, which reports nothing it used, so a number the driver measured would describe its own calls to Docker, not the program"
	case d.wrapper != nil:
		return fmt.Sprintf("the program runs through the binding's wrapper %s, and the driver waits on the wrapper, so the number would describe the wrapper, such as proctor-sandbox's docker client, not the program", d.wrapper.path)
	}
	return ""
}

func (v *validation) checkUsage(d *driver, p protocol.ValidateParams) {
	why := d.unmeasured()
	if why == "" {
		return
	}
	ex, _ := p.Expect.(map[string]any)
	for _, matcher := range slices.Sorted(maps.Keys(ex)) {
		for _, path := range claimPaths(ex[matcher]) {
			if u, isUsage := usagePath(path); isUsage {
				v.add(expectRule, "$.expect."+matcher, "%s: the fact has no %s here: %s; have the program measure what it uses and print it", path, strings.TrimPrefix(u, "$."), why)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Save)) {
		if u, isUsage := usagePath(p.Save[name]); isUsage {
			v.add(expectRule, "$.save."+name, "%s: the fact has no %s here: %s; have the program measure what it uses and print it", p.Save[name], strings.TrimPrefix(u, "$."), why)
		}
	}
}

func (v *validation) checkStdinWrite(raw any) {
	args, isObject := raw.(map[string]any)
	if !isObject {
		v.add(processRule, "$.with", "with must be an object with text, keys, paste or close: true")
		return
	}
	closeAfter, _ := args["close"].(bool)
	_, hasText := args["text"]
	_, hasKeys := args["keys"]
	_, hasPaste := args["paste"]
	switch {
	case !hasText && !hasKeys && !hasPaste && !closeAfter:
		v.add(processRule, "$.with", "a cli.stdin step needs text to write, keys to press, paste or close: true")
		return
	case closeAfter && (hasKeys || hasPaste):
		v.add(processRule, "$.with.close", "close is for a program that reads pipes, and keys and paste for one on a terminal, which has no stdin to close; give one or the other")
	}
	for _, name := range []string{"text", "paste"} {
		raw, has := args[name]
		if !has {
			continue
		}
		s, isText := raw.(string)
		at := "$.with." + name
		switch {
		case !isText:
			v.add(processRule, at, "%s must be text, not %s", name, show(raw))
		case len(s) > stdinLimit:
			v.add(processRule, at, "%s holds %d bytes; at most %d are allowed", name, len(s), stdinLimit)
		case strings.ContainsRune(s, 0):
			v.add(processRule, at, "%s can't hold a NUL character", name)
		default:
			v.refs(at, s)
		}
	}
	if hasKeys {
		list, isList := args["keys"].([]any)
		switch {
		case !isList || len(list) == 0:
			v.add(processRule, "$.with.keys", "keys must be a list of key names, such as [Enter] or [Ctrl+C]; the keys are %s", terminal.KeyNames())
		case len(list) > terminal.MaxKeys:
			v.add(processRule, "$.with.keys", "keys lists %d keys; at most %d are allowed", len(list), terminal.MaxKeys)
		default:
			for i, k := range list {
				name, isText := k.(string)
				if !isText {
					v.add(processRule, fmt.Sprintf("$.with.keys[%d]", i), "a key must be a key name, not %s", show(k))
					continue
				}
				if err := terminal.KeyCheck(name); err != nil {
					v.add(processRule, fmt.Sprintf("$.with.keys[%d]", i), "%v", err)
				}
			}
		}
	}
	v.r.Refs = refs.NamesIn(args)
}

func (v *validation) checkClose(args map[string]any, c *command) {
	a := callArgs{CloseOut: args["close_stdout"] == true, CloseErr: args["close_stderr"] == true}
	if a.CloseOut || a.CloseErr {
		if why := checkClose(c, a, false); why != "" {
			v.add(processRule, "$.with", "%s", why)
		}
	}
}

func (v *validation) checkTerminal(args map[string]any, c *command, op string) {
	_, cols := args["cols"]
	_, rows := args["rows"]
	_, background := args["background"]
	if !c.Terminal {
		if cols || rows || background {
			v.add(processRule, "$.with", "cols, rows and background are for a command with terminal: true; command %s runs with pipes", c.Name)
		}
		return
	}
	switch {
	case op != opStart:
		v.add(processRule, "$.do", "command %s runs on a terminal, so a step starts it with cli.start, types into it with cli.stdin and reads its screen with cli.screen; cli.run can't run it", c.Name)
		return
	case args["stdin"] != nil || args["close_stdin"] == true:
		v.add(processRule, "$.with", "command %s runs on a terminal, which has no stdin to fill or close when it starts; type into it with cli.stdin once it runs", c.Name)
	}
}

func exactTargets(c *command, extra []string) []string {
	out := make([]string, 0, len(c.reported()))
	for _, t := range c.reported() {
		if len(extra) == 0 {
			out = append(out, t)
			continue
		}
		out = append(out, t+"/"+strings.Join(extra, "/"))
	}
	return out
}

func (v *validation) checkExtra(args map[string]any, c *command) []string {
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
	case c.ExtraArgs == 0:
		v.add(argsRule, "$.with.args", "command %s takes no arguments from a step (extra_args is 0); its fixed args are %s", c.Name, show(c.Args))
		return nil
	case len(list) > c.ExtraArgs:
		v.add(argsRule, "$.with.args", "command %s takes at most %s from a step (extra_args), not %d", c.Name, plural.Count(c.ExtraArgs, "argument"), len(list))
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

func (v *validation) checkEnv(args map[string]any, c *command) map[string]string {
	raw, has := args["env"]
	if !has {
		return nil
	}
	set, isObject := raw.(map[string]any)
	switch {
	case !isObject:
		v.add(argsRule, "$.with.env", "env must be an object of variable names and texts, not %s", show(raw))
		return nil
	case len(c.StepEnv) == 0:
		v.add(argsRule, "$.with.env", "command %s lets a step set no variable; list the ones a step may set in its step_env in the cli driver's policy", c.Name)
		return nil
	}
	literal := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(set)) {
		at := "$.with.env." + name
		val, isText := set[name].(string)
		switch {
		case !slices.Contains(c.StepEnv, name):
			v.add(argsRule, at, "command %s doesn't let a step set %s: its step_env lists %s", c.Name, name, strings.Join(c.StepEnv, ", "))
			continue
		case !isText:
			v.add(argsRule, at, "an env value must be text, not %s", show(set[name]))
			continue
		case badText(val):
			v.add(argsRule, at, "an env value can't hold a NUL or a control character other than tab, line feed and carriage return")
		}
		v.refs(at, val)
		if !refs.Has(val) {
			literal[name] = refs.Literal(val)
		}
	}
	return literal
}

func (v *validation) checkArgFiles(repo *repository, c *command, extra []string) {
	list := make([]string, 0, len(c.Args)+len(extra))
	for _, a := range append(append([]string(nil), c.Args...), extra...) {
		if refs.Has(a) {
			a = ""
		}
		list = append(list, a)
	}
	if err := repo.checkArgFiles(c, list, true); err != nil {
		v.add(locationRule, "$.with.args", "%s", strings.TrimSuffix(err.Error(), " ("+locationRule+")"))
	}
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
			v.add(argsRule, at, "${%s} can't be passed to a command; give it a secret through env and the binding's <NAME>_env", n)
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

func (v *validation) checkExpect(p protocol.ValidateParams, c *command) {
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
		v.add(expectRule, "$.expect.equal", "expect.equal[%q] is required: a cli step must say which exit code it expects", exitCodePath)
		return
	case !isNumber || err != nil || value < -1 || value > 255:
		v.add(expectRule, "$.expect.equal", "%s must be an exit code, 0 to 255 (or -1 for a command a signal stopped), not %s", exitCodePath, show(code))
		return
	}
	yes := true
	v.r.StateCheck = &yes
	if c.Kind == protocol.KindObserve && !p.Setup && !claimsOutput(ex) {
		v.add("EXE-03", "$.expect", "an observe command must make a claim that a run printing nothing and exiting at once would fail, such as contains on $.stdout_text, any claim on a field of $.stdout_json or $.stdout_jsonl, or $.timed_out: true; claims on $.exit_code, $.cpu_user_ms, $.cpu_system_ms and $.max_rss_kib, and claims such a run meets, such as $.timed_out: false, an equal of an empty text, absent, excludes or none, show nothing about what the command read, so they don't count")
	}
}

const stdoutJSONLPath = "$.stdout_jsonl"

var silentRun = map[string]any{
	"$.stdout_text":      "",
	"$.stderr_text":      "",
	"$.stdout_jsonl":     []any{},
	"$.stdout_truncated": false,
	"$.stderr_truncated": false,
	"$.overflow":         false,
	"$.timed_out":        false,
	"$.killed":           false,
	"$.duration_ms":      json.Number("0"),
}

func claimsOutput(ex map[string]any) bool {
	for matcher, raw := range ex {
		values, _ := raw.(map[string]any)
		for _, path := range claimPaths(raw) {
			p := canonical(path)
			if _, isUsage := usagePath(path); isUsage || p == exitCodePath || p == "$.command" {
				continue
			}
			ref, has := silentRun[p]
			if matcher == "absent" {
				if absentFailsOnSilentRun(p, has) {
					return true
				}
				continue
			}
			if failsOnSilentRun(matcher, ref, has, values[path]) {
				return true
			}
		}
	}
	return false
}

func absentFailsOnSilentRun(p string, has bool) bool {
	segs, err := jsonpath.ParseQuery(p)
	switch {
	case err != nil:
		return true
	case len(segs) == 1:
		return has
	}
	return len(segs) > 2 || segs[0].IsIndex || "$."+segs[0].Name != stdoutJSONLPath || !segs[1].IsIndex
}

func failsOnSilentRun(matcher string, ref any, has bool, want any) bool {
	if !has {
		return true
	}
	if s, isText := want.(string); isText && refs.Has(s) {
		return matcher != "excludes" && matcher != "differs"
	}
	switch matcher {
	case "present", "excludes", "none", "at_most":
		return false
	case "differs":
		return sameJSON(ref, want)
	case "equal":
		return !sameJSON(ref, want)
	case "matches":
		s, isText := want.(string)
		if !isText {
			return true
		}
		re, err := pattern.Written(s)
		return err != nil || !re.MatchString(fmt.Sprint(ref))
	case "length":
		return !lengthHolds(want, refLength(ref))
	case "at_least":
		n, isNumber := want.(json.Number)
		f, err := n.Float64()
		return !isNumber || err != nil || f > 0
	case "unordered":
		list, _ := want.([]any)
		return len(list) > 0
	}
	return true
}

func sameJSON(a, b any) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && string(x) == string(y)
}

func refLength(ref any) int {
	switch x := ref.(type) {
	case string:
		return len(x)
	case []any:
		return len(x)
	}
	return -1
}

func lengthHolds(want any, n int) bool {
	whole := func(v any) (int64, bool) {
		num, isNumber := v.(json.Number)
		i, err := num.Int64()
		return i, isNumber && err == nil
	}
	if bounds, isBounds := want.(map[string]any); isBounds {
		low, hasLow := whole(bounds["at_least"])
		high, hasHigh := whole(bounds["at_most"])
		return (!hasLow || int64(n) >= low) && (!hasHigh || int64(n) <= high)
	}
	exact, isWhole := whole(want)
	return isWhole && int64(n) == exact
}

func claimPaths(raw any) []string {
	switch x := raw.(type) {
	case map[string]any:
		return slices.Sorted(maps.Keys(x))
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{x}
	}
	return nil
}

func canonical(p string) string {
	c, err := jsonpath.Canonical(p)
	if err != nil {
		return p
	}
	return c
}
