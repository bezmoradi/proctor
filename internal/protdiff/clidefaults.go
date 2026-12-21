package protdiff

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/clipolicy"
	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/model"
)

var (
	defaultsPath   = regexp.MustCompile(`^defaults(?:\.([a-z_]+)(?:\.([A-Za-z_][A-Za-z0-9_]*))?)?(?:\[[0-9]+\])?: `)
	addedCommand   = regexp.MustCompile(`^commands\.([a-z][a-z0-9_-]*): \+ `)
	droppedSetting = regexp.MustCompile(`^commands\.([a-z][a-z0-9_-]*)\.([a-z_]+)(?:\.([A-Za-z_][A-Za-z0-9_]*))?: - `)
)

func cliTimeoutsLonger(name string, was, now any) ([]Weakening, any, any, bool) {
	wasCmds, err := clipolicy.Expand(was)
	if err != nil {
		return nil, nil, nil, false
	}
	nowCmds, err := clipolicy.Expand(now)
	if err != nil {
		return nil, nil, nil, false
	}
	kind := timeoutDrivers[officialCLI]
	wasOwn, wasRest, ok := splitTimeouts(kind, was)
	if !ok {
		return nil, nil, nil, false
	}
	nowOwn, nowRest, ok := splitTimeouts(kind, now)
	if !ok {
		return nil, nil, nil, false
	}
	keepUnpaired(was, now, wasRest, nowRest, kind.listKey, clipolicy.Timeout)
	var out []Weakening
	weaken := func(format string, args ...any) {
		out = append(out, Weakening{Driver: name, Kind: "driver_timeout_longer", Detail: fmt.Sprintf(format, args...)})
	}
	b, h := defaultsValue(was, clipolicy.Timeout), defaultsValue(now, clipolicy.Timeout)
	inherit, own := reachedBy(nowCmds, clipolicy.Timeout)
	if h == "" {
		inherit = slices.DeleteFunc(inherit, func(c string) bool { return !wasCmds[c].Inherits(clipolicy.Timeout) })
	}
	if b != h && len(inherit) > 0 {
		dropDefault(wasRest, clipolicy.Timeout)
		dropDefault(nowRest, clipolicy.Timeout)
		inherits := "inherit" + verbEnding(len(inherit))
		if h == "" {
			inherits = "inherited"
		}
		who := fmt.Sprintf("%s %s %s it", nounFor("command", len(inherit)), strings.Join(inherit, ", "), inherits)
		if len(own) > 0 {
			who += fmt.Sprintf(" (%s set%s %s own)", strings.Join(own, ", "), verbEnding(len(own)), pronoun(len(own)))
		}
		them := model.Plural(len(inherit), "it", "them")
		bd, berr := duration.Parse(b)
		hd, herr := duration.Parse(h)
		switch {
		case b == "":
			weaken("defaults.timeout %s was added; %s, so steps that run %s without a timeout of their own now wait up to %s instead of the default call timeout, and a step's own timeout may be that long", h, who, them, h)
		case h == "":
			weaken("defaults.timeout %s was removed; %s, so steps that run %s without a timeout of their own now wait for the default call timeout, 10s or time_limits.max_call if that is shorter", b, who, them)
		case berr != nil || herr != nil:
			weaken("defaults.timeout %s became %s, but one side doesn't parse; %s; read the file diff", b, h, who)
		case hd > bd:
			weaken("defaults.timeout %s became %s; %s, so a slower call may now pass instead of timing out, and a step's own timeout may be that long", b, h, who)
		}
	}
	for _, command := range sortedKeys(wasOwn) {
		if _, kept := nowOwn[command]; !kept || wasOwn[command] == nowOwn[command] {
			continue
		}
		wasC, nowC := wasCmds[command], nowCmds[command]
		b, _ := wasC.Fields[clipolicy.Timeout].(string)
		h, _ := nowC.Fields[clipolicy.Timeout].(string)
		if b == h {
			continue
		}
		what := fmt.Sprintf("command %s's timeout", command)
		bShown, hShown := b+fromDefaults(wasC), h+fromDefaults(nowC)
		bd, berr := duration.Parse(b)
		hd, herr := duration.Parse(h)
		switch {
		case b == "":
			weaken("%s %s was added; steps that run it without a timeout of their own now wait up to %s instead of the default call timeout, and a step's own timeout may be that long", what, hShown, h)
		case h == "":
			weaken("%s %s was removed; steps that run it without a timeout of their own now wait for the default call timeout, 10s or time_limits.max_call if that is shorter", what, bShown)
		case berr != nil || herr != nil:
			weaken("%s %s became %s, but one side doesn't parse; read the file diff", what, bShown, hShown)
		case hd > bd:
			weaken("%s %s became %s; a slower call may now pass instead of timing out, and a step's own timeout may be that long", what, bShown, hShown)
		}
	}
	return out, wasRest, nowRest, true
}

func fromDefaults(c clipolicy.Command) string {
	if c.Inherits(clipolicy.Timeout) {
		return " (from defaults.timeout)"
	}
	return ""
}

func verbEnding(n int) string {
	if n == 1 {
		return "s"
	}
	return ""
}

func pronoun(n int) string {
	if n == 1 {
		return "its"
	}
	return "their"
}

func defaultsValue(policy any, key string) string {
	pol, _ := policy.(map[string]any)
	d, _ := pol[clipolicy.DefaultsKey].(map[string]any)
	v, _ := d[key].(string)
	return v
}

func dropDefault(policy any, key string) {
	pol, isObject := policy.(map[string]any)
	if !isObject {
		return
	}
	d, isObject := pol[clipolicy.DefaultsKey].(map[string]any)
	if !isObject {
		return
	}
	kept := maps.Clone(d)
	delete(kept, key)
	if len(kept) == 0 {
		delete(pol, clipolicy.DefaultsKey)
		return
	}
	pol[clipolicy.DefaultsKey] = kept
}

func reachedBy(commands map[string]clipolicy.Command, key string) (inherit, own []string) {
	for _, name := range sortedKeys(commands) {
		switch from := commands[name].From[key]; {
		case key == clipolicy.Env:
			inherit = append(inherit, name)
		case from == "" || strings.HasPrefix(from, clipolicy.DefaultsKey+"."):
			inherit = append(inherit, name)
		default:
			own = append(own, name)
		}
	}
	return inherit, own
}

func cliPolicyChanged(name string, was, now, head any) Weakening {
	was, now = alignDefaults(was, now)
	w := policyChanged(name, "", was, now)
	commands, err := clipolicy.Expand(head)
	if err != nil {
		return w
	}
	for i, line := range w.Changes {
		w.Changes[i] = line + cliNote(line, commands)
	}
	return w
}

func cliNote(line string, commands map[string]clipolicy.Command) string {
	if m := defaultsPath.FindStringSubmatch(line); m != nil {
		key := m[1]
		if key == clipolicy.FixedEnv && m[2] != "" {
			key += "." + m[2]
		}
		if key == "" || key == clipolicy.FixedEnv {
			key = clipolicy.Env
		}
		inherit, own := reachedBy(commands, key)
		reach := "reaches no command"
		if len(inherit) > 0 {
			reach = fmt.Sprintf("reaches %s %s", nounFor("command", len(inherit)), strings.Join(inherit, ", "))
		}
		if len(own) > 0 {
			reach += fmt.Sprintf("; %s set%s %s own", strings.Join(own, ", "), verbEnding(len(own)), pronoun(len(own)))
		}
		return " (" + reach + ")"
	}
	if m := addedCommand.FindStringSubmatch(line); m != nil {
		if inherited := inheritedKeys(commands[m[1]]); inherited != "" {
			return " (from defaults: " + inherited + ")"
		}
		return ""
	}
	if m := droppedSetting.FindStringSubmatch(line); m != nil {
		key := m[2]
		if m[3] != "" {
			key += "." + m[3]
		}
		c := commands[m[1]]
		if c.Inherits(key) {
			return fmt.Sprintf(" (it now takes %s: %s)", c.From[key], canonical(lookup(c.Fields, key)))
		}
	}
	return ""
}

func lookup(fields map[string]any, key string) any {
	top, sub, nested := strings.Cut(key, ".")
	if !nested {
		return fields[top]
	}
	m, _ := fields[top].(map[string]any)
	return m[sub]
}

func inheritedKeys(c clipolicy.Command) string {
	var parts []string
	for _, key := range clipolicy.Shared {
		switch key {
		case clipolicy.Env:
			names, _ := c.Fields[key].([]any)
			var inherited []any
			for _, n := range names {
				if s, _ := n.(string); c.Inherits(key + "." + s) {
					inherited = append(inherited, s)
				}
			}
			if len(inherited) > 0 {
				parts = append(parts, key+": "+canonical(inherited))
			}
		case clipolicy.FixedEnv:
			values, _ := c.Fields[key].(map[string]any)
			for _, n := range sortedKeys(values) {
				if c.Inherits(key + "." + n) {
					parts = append(parts, key+"."+n+": "+canonical(values[n]))
				}
			}
		default:
			if c.Inherits(key) {
				parts = append(parts, key+": "+canonical(c.Fields[key]))
			}
		}
	}
	return strings.Join(parts, ", ")
}

func alignDefaults(was, now any) (any, any) {
	wasPol, wasObject := was.(map[string]any)
	nowPol, nowObject := now.(map[string]any)
	if !wasObject || !nowObject {
		return was, now
	}
	wasD, wasHas := wasPol[clipolicy.DefaultsKey].(map[string]any)
	nowD, nowHas := nowPol[clipolicy.DefaultsKey].(map[string]any)
	_, wasRaw := wasPol[clipolicy.DefaultsKey]
	_, nowRaw := nowPol[clipolicy.DefaultsKey]
	if wasRaw && !wasHas || nowRaw && !nowHas || !wasHas && !nowHas {
		return was, now
	}
	wasD, nowD = maps.Clone(wasD), maps.Clone(nowD)
	if wasD == nil {
		wasD = map[string]any{}
	}
	if nowD == nil {
		nowD = map[string]any{}
	}
	empty := map[string]any{clipolicy.Env: []any{}, clipolicy.FixedEnv: map[string]any{}}
	for key, zero := range empty {
		_, inWas := wasD[key]
		_, inNow := nowD[key]
		switch {
		case inWas && !inNow:
			nowD[key] = zero
		case inNow && !inWas:
			wasD[key] = zero
		}
	}
	wasOut, nowOut := maps.Clone(wasPol), maps.Clone(nowPol)
	wasOut[clipolicy.DefaultsKey], nowOut[clipolicy.DefaultsKey] = wasD, nowD
	return wasOut, nowOut
}
