package simhttp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"proctor/simulators/simyaml"
)

const (
	openBraces    = "{{"
	closeBraces   = "}}"
	escapedBraces = `{{"{{"}}`
	templateForms = "{{path.<name>}}, {{query.<name>}}, {{body.<path>}} and {{seq}}"
)

type tpart struct {
	text string
	name string
}

func splitTemplate(s string) ([]tpart, error) {
	var parts []tpart
	var lit strings.Builder
	for {
		j := strings.Index(s, openBraces)
		if j < 0 {
			lit.WriteString(s)
			break
		}
		for j+2 < len(s) && s[j+2] == '{' {
			j++
		}
		lit.WriteString(s[:j])
		s = s[j:]
		if strings.HasPrefix(s, escapedBraces) {
			lit.WriteString(openBraces)
			s = s[len(escapedBraces):]
			continue
		}
		end := strings.Index(s[2:], closeBraces)
		if end < 0 {
			return nil, fmt.Errorf("%q opens {{ that no }} closes; for a literal {{ write %s, or answer with a file, which isn't templated", s, escapedBraces)
		}
		if lit.Len() > 0 {
			parts = append(parts, tpart{text: lit.String()})
			lit.Reset()
		}
		parts = append(parts, tpart{name: s[2 : 2+end]})
		s = s[2+end+2:]
	}
	if lit.Len() > 0 {
		parts = append(parts, tpart{text: lit.String()})
	}
	return parts, nil
}

func bodyPath(name string) ([]string, bool) {
	rest, ok := strings.CutPrefix(name, "body.")
	if !ok {
		return nil, false
	}
	segs := strings.Split(rest, ".")
	for _, s := range segs {
		if s == "" || strings.ContainsAny(s, " \t{}") {
			return nil, false
		}
	}
	return segs, true
}

func (r *Route) checkTemplateName(name string) error {
	switch {
	case name == "seq":
	case strings.HasPrefix(name, "path."):
		if !r.params[strings.TrimPrefix(name, "path.")] {
			return fmt.Errorf("template {{%s}}: the path has no {%s}", name, strings.TrimPrefix(name, "path."))
		}
	case strings.HasPrefix(name, "query.") && len(name) > len("query."):
	case strings.HasPrefix(name, "body."):
		if _, ok := bodyPath(name); !ok {
			return fmt.Errorf("template {{%s}}: a body path is names or list indexes joined by dots, such as {{body.params.id}} or {{body.items.0.id}}", name)
		}
	default:
		return fmt.Errorf("unknown template {{%s}}; only %s are supported; for a literal {{ write %s, or answer with a file, which isn't templated", name, templateForms, escapedBraces)
	}
	return nil
}

func (r *Route) checkTemplates(s string, n *yaml.Node) error {
	parts, err := splitTemplate(s)
	if err != nil {
		return simyaml.NodeErrAt(n, "route %s: %v", r.ID, err)
	}
	for _, p := range parts {
		if p.text != "" {
			continue
		}
		if err := r.checkTemplateName(p.name); err != nil {
			return simyaml.NodeErrAt(n, "route %s: %v", r.ID, err)
		}
	}
	return nil
}

type answerInput struct {
	params  map[string]string
	query   map[string][]string
	body    any
	hasJSON bool
	seq     uint64
}

func (in answerInput) lookup(segs []string) (any, bool) {
	if !in.hasJSON {
		return nil, false
	}
	v := in.body
	for _, s := range segs {
		switch x := v.(type) {
		case map[string]any:
			e, ok := x[s]
			if !ok {
				return nil, false
			}
			v = e
		case []any:
			i, err := strconv.Atoi(s)
			if err != nil || i < 0 || i >= len(x) || strconv.Itoa(i) != s {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}

func (in answerInput) text(name string) string {
	switch {
	case name == "seq":
		return strconv.FormatUint(in.seq, 10)
	case strings.HasPrefix(name, "path."):
		return in.params[strings.TrimPrefix(name, "path.")]
	case strings.HasPrefix(name, "query."):
		if v := in.query[strings.TrimPrefix(name, "query.")]; len(v) > 0 {
			return v[0]
		}
	case strings.HasPrefix(name, "body."):
		segs, _ := bodyPath(name)
		v, ok := in.lookup(segs)
		if !ok || v == nil {
			return ""
		}
		switch x := v.(type) {
		case string:
			return x
		case json.Number:
			return x.String()
		case bool:
			return strconv.FormatBool(x)
		}
		b, err := compactJSON(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
	return ""
}

func (in answerInput) value(s string) (any, bool) {
	parts, err := splitTemplate(s)
	if err != nil || len(parts) != 1 || parts[0].text != "" {
		return nil, false
	}
	name := parts[0].name
	if name == "seq" {
		return json.Number(strconv.FormatUint(in.seq, 10)), true
	}
	if segs, ok := bodyPath(name); ok {
		v, found := in.lookup(segs)
		if !found {
			return nil, true
		}
		return v, true
	}
	return nil, false
}

func (in answerInput) expand(s string) string {
	parts, err := splitTemplate(s)
	if err != nil {
		return s
	}
	var b strings.Builder
	for _, p := range parts {
		if p.text != "" {
			b.WriteString(p.text)
			continue
		}
		b.WriteString(in.text(p.name))
	}
	return b.String()
}

func (in answerInput) fill(v any) any {
	switch x := v.(type) {
	case string:
		if whole, ok := in.value(x); ok {
			return whole
		}
		return in.expand(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = in.fill(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = in.fill(e)
		}
		return out
	}
	return v
}

func headerText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

func compactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
