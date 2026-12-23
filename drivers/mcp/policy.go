package mcp

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/schema"
	"github.com/bezmoradi/proctor/protocol/simprobe"
)

const (
	toolPrefix   = "tools: "
	methodPrefix = "methods: "
	maxName      = 128
	maxTargets   = 16
)

type entry struct {
	Kind        string   `json:"kind"`
	Targets     []string `json:"targets"`
	Destructive bool     `json:"destructive"`
}

type policy struct {
	Tools     map[string]*entry `json:"tools"`
	Methods   map[string]*entry `json:"methods"`
	SimTarget bool              `json:"sim_target"`
}

var readMethods = map[string]string{
	"ping":                     "",
	"tools/list":               "tools",
	"resources/list":           "resources",
	"resources/templates/list": "resources",
	"resources/read":           "resources",
	"prompts/list":             "prompts",
	"prompts/get":              "prompts",
}

func readMethodNames() string {
	return strings.Join(slices.Sorted(maps.Keys(readMethods)), ", ")
}

func ownMethod(m string) string {
	switch {
	case m == "initialize":
		return "mcp.connect sends initialize, with notifications/initialized after it, and keeps the session it opens"
	case m == "tools/call":
		return "a tool is called with mcp.call_tool, which calls only the tools the policy declares"
	case strings.HasPrefix(m, "notifications/"):
		return "a notification gets no answer, so a request step couldn't check it"
	}
	return ""
}

func toolKey(name string) string   { return toolPrefix + name }
func methodKey(name string) string { return methodPrefix + name }

func (e *entry) reported(fallback string) []string {
	if len(e.Targets) > 0 {
		return e.Targets
	}
	return []string{fallback}
}

func parsePolicy(raw any) (policy, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	if raw == nil {
		return policy{}, nil
	}
	if found := schema.Check(PolicySchema, raw); len(found) > 0 {
		for _, m := range found {
			bad("%s", m)
		}
		return policy{}, ruleError(msgs, PolicyRule)
	}
	var pol policy
	if err := protocol.Decode(raw, &pol); err != nil {
		return policy{}, ruleError([]string{"policy: " + err.Error()}, PolicyRule)
	}
	if _, err := simprobe.Allowed(raw); err != nil {
		bad("%s", strings.TrimPrefix(err.Error(), "policy: "))
	}
	if len(pol.Tools) > MaxEntries {
		bad("tools declares %d tools; at most %d are allowed", len(pol.Tools), MaxEntries)
	}
	if len(pol.Methods) > MaxEntries {
		bad("methods declares %d methods; at most %d are allowed", len(pol.Methods), MaxEntries)
	}
	for _, name := range slices.Sorted(maps.Keys(pol.Tools)) {
		at := "tools." + name
		if why := nameProblem(name, true); why != "" {
			bad("tool name %q %s", name, why)
		}
		checkEntry(bad, at, pol.Tools[name])
	}
	for _, name := range slices.Sorted(maps.Keys(pol.Methods)) {
		at := "methods." + name
		switch {
		case nameProblem(name, false) != "":
			bad("method name %q %s", name, nameProblem(name, false))
		case ownMethod(name) != "":
			bad("%s can't be declared: %s", at, ownMethod(name))
		default:
			if _, isRead := readMethods[name]; isRead {
				bad("%s is a read the driver knows already (%s), so mcp.request sends it without a policy entry; remove it", at, readMethodNames())
			}
		}
		checkEntry(bad, at, pol.Methods[name])
	}
	if len(msgs) > 0 {
		return policy{}, ruleError(msgs, PolicyRule)
	}
	return pol, nil
}

func checkEntry(bad func(string, ...any), at string, e *entry) {
	if e == nil {
		bad("%s needs kind: act or observe", at)
		return
	}
	switch {
	case e.Kind == protocol.KindAct && len(e.Targets) == 0:
		bad("%s acts, so it needs targets: the names of what it changes, such as targets: [notes], which a later read of one of them checks (EXE-07)", at)
	case e.Destructive && e.Kind != protocol.KindAct:
		bad("%s is destructive but observes; only an act can be destructive, so drop destructive or make it an act", at)
	case len(e.Targets) > maxTargets:
		bad("%s has %d targets; at most %d are allowed", at, len(e.Targets), maxTargets)
	}
	seen := map[string]bool{}
	for i, t := range e.Targets {
		switch {
		case strings.TrimSpace(t) == "":
			bad("%s.targets[%d] is empty", at, i)
		case strings.ContainsAny(t, " \t") || strings.ContainsFunc(t, unicode.IsControl):
			bad("%s.targets[%d] %q holds a space or a control character", at, i, t)
		case strings.Contains(t, "${"):
			bad("%s.targets[%d] %q holds ${...}; a target is a fixed name, with {} standing for any text in one / segment", at, i, t)
		case strings.HasPrefix(t, "/") || strings.HasSuffix(t, "/") || strings.Contains(t, "//"):
			bad("%s.targets[%d] %q has an empty / segment", at, i, t)
		case seen[t]:
			bad("%s.targets names %q twice", at, t)
		}
		seen[t] = true
	}
}

func nameProblem(name string, placeholders bool) string {
	switch {
	case name == "":
		return "is empty"
	case !utf8.ValidString(name):
		return "isn't valid UTF-8"
	case utf8.RuneCountInString(name) > maxName:
		return fmt.Sprintf("is longer than %d characters", maxName)
	case strings.ContainsAny(name, " \t") || strings.ContainsFunc(name, unicode.IsControl):
		return "holds a space or a control character"
	case strings.Contains(name, "${"):
		if placeholders {
			return "holds ${...}; write {} where a step's name holds a reference, such as {}_echo for ${server}_echo"
		}
		return "holds ${...}; a method is written as the server knows it"
	case !placeholders && strings.ContainsAny(name, "{}"):
		return "holds { or }; a method is written as the server knows it"
	}
	return ""
}
