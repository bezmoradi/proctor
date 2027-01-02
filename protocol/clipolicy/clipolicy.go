package clipolicy

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	CommandsKey = "commands"
	MaxCommands = 500
	DefaultsKey = "defaults"
	Dir         = "dir"
	Env         = "env"
	FixedEnv    = "fixed_env"
	Grace       = "grace"
	StepEnv     = "step_env"
	Timeout     = "timeout"
)

var Shared = []string{Dir, Env, FixedEnv, Grace, Timeout}

const sharedList = "fixed_env, env, dir, timeout and grace"

const familyAdvice = "give each variable once: env for a value from the binding, fixed_env for a value fixed here, step_env for one a step sets"

type Command struct {
	Fields map[string]any
	From   map[string]string
}

func (c Command) Inherits(key string) bool {
	return strings.HasPrefix(c.From[key], DefaultsKey+".")
}

type Problems []string

func (p Problems) Error() string {
	return strings.Join(p, "; ")
}

func CommandPlace(name, key string) string {
	return CommandsKey + "." + name + "." + key
}

func DefaultsPlace(key string) string {
	return DefaultsKey + "." + key
}

func Expand(policy any) (map[string]Command, error) {
	var probs Problems
	bad := func(format string, args ...any) {
		probs = append(probs, fmt.Sprintf(format, args...))
	}
	pol, isObject := policy.(map[string]any)
	switch {
	case policy == nil:
		bad("is required: the cli driver runs only commands its policy declares, as commands: { <name>: { program, args, kind } }")
		return nil, probs
	case !isObject:
		bad("must be an object with commands, not %s", show(policy))
		return nil, probs
	}
	for _, k := range slices.Sorted(maps.Keys(pol)) {
		if k != CommandsKey && k != DefaultsKey {
			bad("unknown key %q; the cli driver's policy has only commands and defaults", k)
		}
	}
	list, isMap := pol[CommandsKey].(map[string]any)
	switch {
	case !isMap:
		bad("commands must be an object of named commands, not %s", show(pol[CommandsKey]))
	case len(list) == 0:
		bad("commands is empty; declare at least one command")
	}
	defaults := readDefaults(pol, bad)
	out := map[string]Command{}
	for _, name := range slices.Sorted(maps.Keys(list)) {
		own, isObject := list[name].(map[string]any)
		if !isObject {
			bad("commands.%s must be an object of the command's keys, such as { program, kind }, not %s", name, show(list[name]))
			continue
		}
		out[name] = merge(name, own, defaults, bad)
	}
	if len(probs) > 0 {
		return out, probs
	}
	return out, nil
}

type defaultValues struct {
	fields   map[string]any
	env      []string
	fixedEnv map[string]string
}

func readDefaults(pol map[string]any, bad func(string, ...any)) defaultValues {
	var d defaultValues
	raw, has := pol[DefaultsKey]
	if !has {
		return d
	}
	m, isObject := raw.(map[string]any)
	switch {
	case !isObject:
		bad("defaults must be an object of the keys every command takes unless it gives its own, %s, not %s", sharedList, show(raw))
		return d
	case len(m) == 0:
		bad("defaults is empty; give it at least one of %s, or leave it out", sharedList)
		return d
	}
	d.fields = map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		v := m[k]
		switch k {
		case Dir, Timeout, Grace:
			if _, isText := v.(string); !isText {
				bad("defaults.%s must be text, not %s", k, show(v))
				continue
			}
		case Env:
			names, ok := textList(v)
			if !ok {
				bad("defaults.env must be a list of variable names, not %s", show(v))
				continue
			}
			d.env = names
		case FixedEnv:
			values, ok := textMap(v)
			if !ok {
				bad("defaults.fixed_env must be an object of variable names and their text values, not %s", show(v))
				continue
			}
			d.fixedEnv = values
		default:
			bad("defaults: unknown key %q; defaults holds only %s, the keys every command takes unless it gives its own", k, sharedList)
			continue
		}
		d.fields[k] = v
	}
	return d
}

func merge(name string, own map[string]any, d defaultValues, bad func(string, ...any)) Command {
	at := func(key string) string { return CommandPlace(name, key) }
	fields := maps.Clone(own)
	from := map[string]string{}
	for _, k := range Shared {
		v, has := own[k]
		switch {
		case has && v == nil && d.fields[k] != nil:
			bad("%s is null; give it a value, or leave it out to take defaults.%s", at(k), k)
		case has && v == nil:
			bad("%s is null; give it a value, or leave it out", at(k))
		case has:
			from[k] = at(k)
		case d.fields[k] != nil:
			fields[k] = d.fields[k]
			from[k] = DefaultsPlace(k)
		}
	}
	ownEnv, envOK := textList(own[Env])
	ownFixed, fixedOK := textMap(own[FixedEnv])
	ownStep, stepOK := textList(own[StepEnv])
	for i, e := range d.env {
		from[Env+"."+e] = fmt.Sprintf("%s[%d]", DefaultsPlace(Env), i)
	}
	if envOK {
		for i, e := range ownEnv {
			from[Env+"."+e] = fmt.Sprintf("%s[%d]", at(Env), i)
		}
	}
	for e := range d.fixedEnv {
		from[FixedEnv+"."+e] = DefaultsPlace(FixedEnv + "." + e)
	}
	if fixedOK {
		for e := range ownFixed {
			from[FixedEnv+"."+e] = at(FixedEnv + "." + e)
		}
	}
	if len(d.env) > 0 && envOK {
		merged := make([]any, 0, len(d.env)+len(ownEnv))
		for _, e := range d.env {
			merged = append(merged, e)
		}
		for _, e := range ownEnv {
			merged = append(merged, e)
		}
		fields[Env] = merged
	}
	if len(d.fixedEnv) > 0 && fixedOK {
		merged := map[string]any{}
		for k, v := range d.fixedEnv {
			merged[k] = v
		}
		for k, v := range ownFixed {
			merged[k] = v
		}
		fields[FixedEnv] = merged
	}
	if envOK {
		for i, e := range ownEnv {
			place := fmt.Sprintf("%s[%d] %s", at(Env), i, e)
			switch {
			case slices.Contains(d.env, e):
				bad("%s is also in defaults.env, which gives it to every command; leave it out here", place)
			case hasKey(d.fixedEnv, e):
				if _, overridden := ownFixed[e]; !overridden {
					bad("%s is also in defaults.fixed_env; %s", place, familyAdvice)
				}
			}
		}
	}
	if stepOK {
		for i, e := range ownStep {
			place := fmt.Sprintf("%s[%d] %s", at(StepEnv), i, e)
			switch {
			case slices.Contains(d.env, e):
				bad("%s is also in defaults.env; %s", place, familyAdvice)
			case hasKey(d.fixedEnv, e):
				if _, overridden := ownFixed[e]; !overridden {
					bad("%s is also in defaults.fixed_env; %s", place, familyAdvice)
				}
			}
		}
	}
	if fixedOK {
		for _, e := range slices.Sorted(maps.Keys(ownFixed)) {
			if slices.Contains(d.env, e) {
				bad("%s is also in defaults.env; %s", at(FixedEnv+"."+e), familyAdvice)
			}
		}
	}
	return Command{Fields: fields, From: from}
}

func hasKey(m map[string]string, k string) bool {
	_, ok := m[k]
	return ok
}

func textList(v any) ([]string, bool) {
	if v == nil {
		return nil, true
	}
	items, isList := v.([]any)
	if !isList {
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, isText := item.(string)
		if !isText {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func textMap(v any) (map[string]string, bool) {
	if v == nil {
		return nil, true
	}
	m, isObject := v.(map[string]any)
	if !isObject {
		return nil, false
	}
	out := make(map[string]string, len(m))
	for k, item := range m {
		s, isText := item.(string)
		if !isText {
			return nil, false
		}
		out[k] = s
	}
	return out, true
}

func show(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
