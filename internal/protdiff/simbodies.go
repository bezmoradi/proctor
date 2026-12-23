package protdiff

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/pattern"
)

const (
	simOpMatches  = "matches"
	simOpContains = "contains"
)

type simBodyPath struct {
	op    string
	value any
}

func (b simBodyPath) String() string {
	switch b.op {
	case simOpMatches:
		return "matches " + strconv.Quote(fmt.Sprint(b.value))
	case simOpContains:
		return "contains " + canonical(b.value)
	}
	return canonical(b.value)
}

type simAI struct {
	kind       string
	hasExactly bool
	exactly    []string
	include    []string
	prompt     *simValue
	first      *simValue
	system     *simValue
	turn       string
}

func (a *simAI) String() string {
	var conds []string
	if a.hasExactly {
		conds = append(conds, "tools_exactly ["+strings.Join(a.exactly, ", ")+"]")
	}
	if len(a.include) > 0 {
		conds = append(conds, "tools_include ["+strings.Join(a.include, ", ")+"]")
	}
	if a.prompt != nil {
		conds = append(conds, "prompt_matches "+strconv.Quote(a.prompt.pattern))
	}
	if a.first != nil {
		conds = append(conds, "first_prompt_matches "+strconv.Quote(a.first.pattern))
	}
	if a.system != nil {
		conds = append(conds, "system_matches "+strconv.Quote(a.system.pattern))
	}
	if a.turn != "" {
		conds = append(conds, "turn "+a.turn)
	}
	return a.kind + " " + strings.Join(conds, ", ")
}

func (a *simAI) key() any {
	if a == nil {
		return nil
	}
	return []any{a.kind, a.hasExactly, a.exactly, a.include, a.prompt, a.first, a.system, a.turn}
}

func parseSimBodyPaths(n *yaml.Node) (map[string]simBodyPath, error) {
	if n.Kind != yaml.MappingNode {
		return nil, errors.New("match.body_paths isn't a mapping")
	}
	out := map[string]simBodyPath{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i].Value, n.Content[i+1]
		if v.Kind == yaml.MappingNode && len(v.Content) == 2 && (v.Content[0].Value == simOpMatches || v.Content[0].Value == simOpContains) {
			op := v.Content[0].Value
			val, err := nodeValue(v.Content[1])
			if err != nil {
				return nil, err
			}
			if op == simOpMatches {
				src, ok := scalarText(v.Content[1])
				if !ok {
					return nil, errors.New("matches isn't text")
				}
				if _, err := pattern.Whole(src); err != nil {
					return nil, err
				}
				val = src
			}
			out[k] = simBodyPath{op: op, value: val}
			continue
		}
		val, err := nodeValue(v)
		if err != nil {
			return nil, err
		}
		out[k] = simBodyPath{value: val}
	}
	return out, nil
}

func simNames(n *yaml.Node, what string) ([]string, error) {
	list, ok := scalarList(n)
	if !ok {
		return nil, fmt.Errorf("%s isn't a list of tool names", what)
	}
	if list == nil {
		list = []string{}
	}
	sort.Strings(list)
	return list, nil
}

func parseSimAI(kind string, n *yaml.Node) (*simAI, error) {
	if n.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("match.%s isn't a mapping", kind)
	}
	a := &simAI{kind: kind}
	var err error
	if c := nodeChild(n, "tools_exactly"); c != nil {
		if a.exactly, err = simNames(c, "tools_exactly"); err != nil {
			return nil, err
		}
		a.hasExactly = true
	}
	if c := nodeChild(n, "tools_include"); c != nil {
		if a.include, err = simNames(c, "tools_include"); err != nil {
			return nil, err
		}
	}
	if c := nodeChild(n, "turn"); c != nil {
		t, ok := scalarText(c)
		if !ok || t != "first" && t != "followup" {
			return nil, errors.New("turn isn't first or followup")
		}
		a.turn = t
	}
	for _, key := range []string{"prompt_matches", "first_prompt_matches", "system_matches"} {
		c := nodeChild(n, key)
		if c == nil {
			continue
		}
		src, ok := scalarText(c)
		if !ok {
			return nil, fmt.Errorf("%s isn't text", key)
		}
		if _, err := pattern.Whole(src); err != nil {
			return nil, err
		}
		v := &simValue{pattern: src, isRE: true}
		switch key {
		case "prompt_matches":
			a.prompt = v
		case "first_prompt_matches":
			a.first = v
		default:
			a.system = v
		}
	}
	return a, nil
}

func (r *simRoute) parseBodyMatches(m *yaml.Node) error {
	if bn := nodeChild(m, "body_paths"); bn != nil {
		bp, err := parseSimBodyPaths(bn)
		if err != nil {
			return err
		}
		r.bodyPaths = bp
	}
	for _, kind := range simAIKinds {
		if an := nodeChild(m, kind); an != nil {
			a, err := parseSimAI(kind, an)
			if err != nil {
				return err
			}
			r.ai = a
		}
	}
	return nil
}

func (r *simRoute) bodyPathsKey() [][]any {
	var out [][]any
	for _, p := range slices.Sorted(maps.Keys(r.bodyPaths)) {
		out = append(out, []any{p, r.bodyPaths[p].op, canonical(r.bodyPaths[p].value)})
	}
	return out
}

func (r *simRoute) bodyMatchTexts() []string {
	var conds []string
	for _, p := range slices.Sorted(maps.Keys(r.bodyPaths)) {
		conds = append(conds, "body_paths."+p+" "+r.bodyPaths[p].String())
	}
	if r.ai != nil {
		conds = append(conds, r.ai.String())
	}
	return conds
}

func bodyPathNarrower(b, h simBodyPath) bool {
	switch {
	case b.op == h.op && canonical(b.value) == canonical(h.value):
		return true
	case b.op == simOpMatches && h.op == "":
		s, isText := h.value.(string)
		re, err := pattern.Whole(fmt.Sprint(b.value))
		return isText && err == nil && re.MatchString(s)
	}
	return false
}

func bodyMatchesWidened(b, h *simRoute) []string {
	var out []string
	for _, p := range slices.Sorted(maps.Keys(b.bodyPaths)) {
		bv := b.bodyPaths[p]
		hv, kept := h.bodyPaths[p]
		switch {
		case !kept:
			out = append(out, "body_paths."+p+": - "+bv.String())
		case !bodyPathNarrower(bv, hv):
			out = append(out, "body_paths."+p+": "+bv.String()+" -> "+hv.String())
		}
	}
	ba, ha := b.ai, h.ai
	switch {
	case ba == nil:
	case ha == nil || ha.kind != ba.kind:
		out = append(out, ba.kind+": - "+ba.String())
	default:
		out = append(out, aiWidened(ba, ha)...)
	}
	return out
}

func aiWidened(b, h *simAI) []string {
	var out []string
	switch {
	case b.hasExactly && !h.hasExactly:
		out = append(out, b.kind+".tools_exactly: - ["+strings.Join(b.exactly, ", ")+"]")
	case b.hasExactly && strings.Join(b.exactly, "\x00") != strings.Join(h.exactly, "\x00"):
		out = append(out, b.kind+".tools_exactly: ["+strings.Join(b.exactly, ", ")+"] -> ["+strings.Join(h.exactly, ", ")+"]")
	}
	for _, name := range b.include {
		have := h.include
		if h.hasExactly {
			have = h.exactly
		}
		if !slices.Contains(have, name) {
			out = append(out, b.kind+".tools_include: - "+name)
		}
	}
	for _, pair := range []struct {
		key  string
		b, h *simValue
	}{{"prompt_matches", b.prompt, h.prompt}, {"first_prompt_matches", b.first, h.first}, {"system_matches", b.system, h.system}} {
		switch {
		case pair.b == nil:
		case pair.h == nil:
			out = append(out, b.kind+"."+pair.key+": - "+pair.b.String())
		case !valueNarrower(*pair.b, *pair.h):
			out = append(out, b.kind+"."+pair.key+": "+pair.b.String()+" -> "+pair.h.String())
		}
	}
	switch {
	case b.turn == "":
	case h.turn == "":
		out = append(out, b.kind+".turn: - "+b.turn)
	case h.turn != b.turn:
		out = append(out, b.kind+".turn: "+b.turn+" -> "+h.turn)
	}
	return out
}

func bodyMatchesDisjoint(x, y *simRoute) bool {
	for p, xv := range x.bodyPaths {
		yv, both := y.bodyPaths[p]
		if both && xv.op == "" && yv.op == "" && !strings.Contains(p, "[*]") && !strings.Contains(p, "[?") && canonical(xv.value) != canonical(yv.value) {
			return true
		}
	}
	if x.ai != nil && y.ai != nil && x.ai.kind == y.ai.kind && x.ai.turn != "" && y.ai.turn != "" && x.ai.turn != y.ai.turn {
		return true
	}
	if x.ai != nil && y.ai != nil && x.ai.kind == y.ai.kind && x.ai.hasExactly && y.ai.hasExactly && strings.Join(x.ai.exactly, "\x00") != strings.Join(y.ai.exactly, "\x00") {
		return true
	}
	return false
}
