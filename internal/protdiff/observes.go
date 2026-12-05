package protdiff

import (
	"fmt"
	"slices"
	"strings"

	"proctor/internal/expr"
	"proctor/internal/model"
)

const (
	stepActs     = "act"
	stepObserves = "observe"
	stepComputes = "compute"
)

var officialActs = map[string][]string{
	"browser":  {"open", "fill", "click", "navigate", "authenticator", "clock"},
	"cli":      {"start", "signal", "stdin"},
	"compose":  {"run", "start", "signal"},
	"desktop":  {"keys", "type", "audio", "set_clipboard"},
	"dynamodb": {"put", "update", "delete"},
	"grpcstub": {"fail"},
	"http":     {"open"},
	"kafka":    {"produce"},
	"lambda":   {"invoke"},
	"mailstub": {"seed", "fail"},
	"mcp":      {"connect"},
	"oidcstub": {"login"},
	"rabbitmq": {"publish"},
	"sqs":      {"send"},
	"stub":     {"fail", "respond"},
	"ws":       {"connect", "send"},
	"wsstub":   {"script"},
}

var officialComputes = map[string][]string{
	"totp": {"code"},
}

var mcpReadMethods = []string{"ping", "tools/list", "resources/list", "resources/templates/list", "resources/read", "prompts/list", "prompts/get"}

func readMethod(m string) bool { return m == "GET" || m == "HEAD" || m == "OPTIONS" }

func stepKind(c *model.Config, st model.Step) string {
	if c == nil {
		return ""
	}
	name, op, ok := model.SplitDo(st.Do)
	d, declared := c.Drivers[name]
	if !ok || !declared {
		return ""
	}
	if d.Repository() {
		return d.Operations[op]
	}
	with, _ := st.With.(map[string]any)
	text := func(k string) string {
		s, _ := with[k].(string)
		if strings.Contains(s, "${") {
			return ""
		}
		return s
	}
	policy := resolvedPolicy(c, name)
	switch d.Official + "." + op {
	case "http.request":
		return httpRequestKind(text("method"), text("path"), policy)
	case "lambda.url":
		if m, isText := with["method"].(string); isText && strings.Contains(m, "${") {
			return ""
		}
		if readMethod(text("method")) {
			return stepObserves
		}
		return stepActs
	case "cli.run":
		return policyEntryKind(policy, "commands", text("command"))
	case "grpc.call":
		service, method := text("service"), text("method")
		if service == "" || method == "" {
			return ""
		}
		if k := policyEntryKind(policy, "methods", service+"/"+method); k != "" {
			return k
		}
		return policyEntryKind(policy, "methods", service+"/*")
	case "mcp.call_tool":
		return policyEntryKind(policy, "tools", text("name"))
	case "mcp.request":
		m := text("method")
		if slices.Contains(mcpReadMethods, m) {
			return stepObserves
		}
		return policyEntryKind(policy, "methods", m)
	}
	switch {
	case d.Official == "":
		return ""
	case slices.Contains(officialActs[d.Official], op):
		return stepActs
	case slices.Contains(officialComputes[d.Official], op):
		return stepComputes
	}
	return stepObserves
}

func httpRequestKind(method, p string, policy any) string {
	switch {
	case method == "":
		return ""
	case readMethod(method):
		return stepObserves
	}
	p, _, _ = strings.Cut(p, "?")
	pol, _ := policy.(map[string]any)
	entries, _ := pol["reads"].([]any)
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		if m, _ := entry["method"].(string); m == method {
			if ep, _ := entry["path"].(string); p == "" || ep == p {
				return stepObserves
			}
		}
	}
	return stepActs
}

func policyEntryKind(policy any, section, key string) string {
	if key == "" {
		return ""
	}
	pol, _ := policy.(map[string]any)
	entries, _ := pol[section].(map[string]any)
	entry, _ := entries[key].(map[string]any)
	kind, _ := entry["kind"].(string)
	return kind
}

func observesText(c *model.Config, st model.Step) (string, bool) {
	switch stepKind(c, st) {
	case stepObserves:
		return st.Do + " reads rather than acts", true
	case "":
		return "Proctor can't tell from the configuration whether " + orNone(st.Do) + " acts or observes, so it counts as a read", true
	}
	return "", false
}

func (d *stepDiff) compareObservation(b, h model.Step, verify bool) (bool, bool, bool) {
	why, observes := observesText(d.hc, h)
	if !observes {
		why, observes = observesText(d.bc, b)
	}
	if !observes || !verify && len(b.Save) == 0 && len(h.Save) == 0 {
		return false, false, false
	}
	withChanged := canonical(b.With) != canonical(h.With)
	if withChanged {
		d.weaken("observation_changed", 0, "%s, and what it reads changed: with %s became %s; its expectations and saves may now hold on a value that doesn't show what the scenario checks", why, shownWith(b.With), shownWith(h.With))
	}
	onChanged := b.On != h.On
	if onChanged {
		d.weaken("observation_changed", 0, "%s, and the handle it reads changed: on %s became on %s; its expectations and saves may now hold on another session or page than the one the scenario checks", why, orNone(b.On), orNone(h.On))
	}
	saveChanged := false
	for _, name := range sortedKeys(b.Save) {
		if now, kept := h.Save[name]; !kept || now != b.Save[name] {
			saveChanged = true
		}
	}
	if saveChanged {
		d.weaken("observation_changed", 0, "%s, and what it saves changed: save %s became %s; a later step that uses a saved value now compares with something else", why, canonical(b.Save), canonical(h.Save))
	}
	return withChanged, onChanged, saveChanged
}

func appAnswerRefs(v any) []string {
	if list, isList := v.([]string); isList {
		v = anyList(list)
	}
	var out []string
	for _, n := range expr.NamesIn(v) {
		if (expr.VarName(n) || expr.IsFixture(n)) && !containsString(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func anyList(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

func savedRefText(names []string) string {
	shown := make([]string, len(names))
	for i, n := range names {
		shown[i] = fmt.Sprintf("${%s}", n)
	}
	return strings.Join(shown, ", ")
}
