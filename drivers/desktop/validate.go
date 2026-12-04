package desktop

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
)

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

var operations = map[string]struct {
	kind string
	args map[string]any
}{
	OpKeys:         {protocol.KindAct, KeysArgs},
	OpType:         {protocol.KindAct, TypeArgs},
	OpAudio:        {protocol.KindAct, AudioArgs},
	OpClipboard:    {protocol.KindObserve, ClipboardArgs},
	OpSetClipboard: {protocol.KindAct, SetClipboardArgs},
	OpWindow:       {protocol.KindObserve, WindowArgs},
	OpText:         {protocol.KindObserve, WindowArgs},
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	op, known := operations[p.Op]
	v := &validation{r: protocol.ValidateResult{Kind: op.kind, Problems: []protocol.Problem{}, Refs: []string{}}}
	if !known {
		v.add("EXE-01", "$.do", "the desktop driver has no operation %q; it has %s", p.Op, strings.Join(sortedKeys(operations), ", "))
		return v.r, nil
	}
	v.r.Refs = refs.NamesIn(p.Args)
	refuseFill(v.add, "$.with", p.Args, "a desktop step")
	args, _ := p.Args.(map[string]any)
	if args == nil || len(schema.Check(op.args, p.Args, schema.AllowRefs)) > 0 {
		return v.r, nil
	}
	if op.kind == protocol.KindObserve && p.Setup {
		v.add("FIX-03", "$.do", "desktop.%s reads the desktop, so it's a verification step; setup goes through an act, such as desktop.keys, or the application", p.Op)
	}
	alias, hasWindow := d.windowArg(v, args)
	target := displayTarget
	if alias != "" {
		target = windowTarget + alias
	}
	switch p.Op {
	case OpKeys:
		v.keys(args)
		v.r.Targets = []string{target}
		if alias != "" {
			v.r.Targets = append(v.r.Targets, clipboardTarget, primaryTarget)
		}
	case OpType:
		if s, ok := args["text"].(string); ok && strings.ContainsRune(s, 0) {
			v.add(ArgRule, "$.with.text", "text can't hold a NUL character")
		}
		v.r.Targets = []string{target}
	case OpAudio:
		v.soundFile(args["file"], "$.with.file")
		v.r.Targets = []string{displayTarget}
	case OpClipboard:
		v.selection(args)
		v.r.Targets = []string{selectionTarget(args)}
	case OpSetClipboard:
		v.selection(args)
		if s, ok := args["text"].(string); ok && strings.ContainsRune(s, 0) {
			v.add(ArgRule, "$.with.text", "text can't hold a NUL character")
		}
		v.r.Targets = []string{selectionTarget(args)}
		v.r.Destructive = true
	case OpWindow, OpText:
		if !hasWindow {
			return v.r, nil
		}
		v.r.Targets = []string{target}
	}
	if len(v.r.Targets) > 0 {
		v.r.ExactTargets = append([]string{}, v.r.Targets...)
		v.r.FixedTarget = true
	}
	return v.r, nil
}

func (d *Driver) windowArg(v *validation, args map[string]any) (string, bool) {
	raw, has := args["window"]
	if !has {
		return "", false
	}
	alias, _ := raw.(string)
	switch {
	case refs.Has(alias):
		v.add(ArgRule, "$.with.window", "window must name a window alias from the policy as written, not through ${...}")
	case d.policy.Windows[alias] == nil && len(d.aliases) == 0:
		v.add(WindowRule, "$.with.window", "window %q isn't declared: the desktop driver's policy in proctor.yaml has no windows; declare it as windows: { %s: { title: <its title> } }", alias, alias)
	case d.policy.Windows[alias] == nil:
		v.add(WindowRule, "$.with.window", "window %q isn't an alias in the desktop driver's policy in proctor.yaml (aliases: %s)", alias, strings.Join(d.aliases, ", "))
	default:
		v.r.Uses = []string{entryPrefix + alias}
		return alias, true
	}
	return "", false
}

func (v *validation) keys(args map[string]any) {
	list, _ := args["keys"].([]any)
	held := map[string]int{}
	waits := 0
	for i, raw := range list {
		at := fmt.Sprintf("$.with.keys[%d]", i)
		item, _ := raw.(map[string]any)
		if len(item) != 1 {
			v.add(ArgRule, at, "each entry of keys has exactly one of press, down, up and wait_ms")
			continue
		}
		for kind, val := range item {
			if kind == "wait_ms" {
				n, ok := wholeNumber(val)
				if !ok {
					v.add(ArgRule, at+".wait_ms", "wait_ms must be written as a number of milliseconds, not through ${...}, so the chain's timing is reviewed with it")
					continue
				}
				waits += n
				continue
			}
			combo, _ := val.(string)
			if !comboRE.MatchString(combo) {
				v.add(ArgRule, at+"."+kind, "%q isn't a key or a combination such as ctrl+shift+a: give X keysym names, such as Return, BackSpace, F5, ctrl, shift, alt or super, joined with +, as written, not through ${...}", combo)
				continue
			}
			switch kind {
			case "down":
				if _, again := held[combo]; again {
					v.add(ArgRule, at+".down", "%s is already held down by keys[%d]; release it with up before pressing it again", combo, held[combo])
				}
				held[combo] = i
			case "up":
				if _, down := held[combo]; !down {
					v.add(ArgRule, at+".up", "up %s releases nothing: no earlier entry holds %s down; release exactly what a down entry pressed", combo, combo)
				}
				delete(held, combo)
			}
		}
	}
	for _, combo := range sortedKeys(held) {
		v.add(ArgRule, fmt.Sprintf("$.with.keys[%d].down", held[combo]), "%s is held down and never released; end the chain with up: %s, so no key stays down after the step", combo, combo)
	}
	if waits > MaxWaitMS {
		v.add(ArgRule, "$.with.keys", "the chain waits %d ms in all; at most %d ms is allowed", waits, MaxWaitMS)
	}
	audio, has := args["audio"].(map[string]any)
	if !has {
		return
	}
	v.soundFile(audio["file"], "$.with.audio.file")
	start := 0
	if raw, set := audio["start_ms"]; set {
		n, ok := wholeNumber(raw)
		if !ok {
			v.add(ArgRule, "$.with.audio.start_ms", "start_ms must be written as a number of milliseconds, not through ${...}")
			return
		}
		start = n
	}
	if start >= waits {
		v.add(ArgRule, "$.with.audio.start_ms", "the sound starts %d ms into a chain that waits %d ms in all, so the chain would end before it plays; add a wait_ms that holds the keys while it plays", start, waits)
	}
}

func (v *validation) soundFile(raw any, at string) {
	f, _ := raw.(string)
	if !strings.HasSuffix(strings.ToLower(f), ".wav") {
		v.add(ArgRule, at, "%q must be a WAV file in proctor/, named relative to it and ending in .wav", f)
	}
}

func (v *validation) selection(args map[string]any) {
	if s, ok := args["selection"].(string); ok && refs.Has(s) {
		v.add(ArgRule, "$.with.selection", "selection must be written as clipboard or primary, not through ${...}")
	}
}

func selectionTarget(args map[string]any) string {
	if s, _ := args["selection"].(string); s == "primary" {
		return primaryTarget
	}
	return clipboardTarget
}

func wholeNumber(v any) (int, bool) {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	case float64:
		return int(n), n == float64(int(n))
	case int:
		return n, true
	}
	return 0, false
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
