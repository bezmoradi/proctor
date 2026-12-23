package main

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/control"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	linesArg   = "header_lines"
	chunkedArg = "chunked"
)

type headerLine struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
}

var headerLinesSchema = map[string]any{
	"type":     "array",
	"minItems": 1,
	"items": map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"name": map[string]any{"type": "string"}, "value": scalar},
		"required":             []string{"name", "value"},
		"additionalProperties": false,
	},
}

func isContentType(name string) bool { return strings.EqualFold(name, "content-type") }

func lineNames(args map[string]any) []string {
	list, _ := args[linesArg].([]any)
	var out []string
	for _, l := range list {
		m, _ := l.(map[string]any)
		if name, ok := m["name"].(string); ok {
			out = append(out, name)
		}
	}
	return out
}

func (v *validation) checkHeaderLines(args, headers map[string]any) {
	list, _ := args[linesArg].([]any)
	for i, l := range list {
		at := fmt.Sprintf("$.with.%s[%d]", linesArg, i)
		m, _ := l.(map[string]any)
		name, isText := m["name"].(string)
		if !isText {
			continue
		}
		if refs.Has(name) {
			v.add("EXE-01", at+".name", "header name %q refers to a value known only once the step runs; write the name, or take it from a table's column with ${row.<column>}", name)
			continue
		}
		name = refs.Literal(name)
		if rule, why := forbiddenHeader(name); rule != "" {
			v.add(rule, at+".name", "header %q can't be set by a specification: %s", name, why)
			continue
		}
		if !validHeaderName(name) {
			v.add("EXE-01", at+".name", "header name %q is not a valid HTTP header name; use letters, digits and -, such as X-Request-Id", name)
			continue
		}
		if hasHeader(headers, strings.ToLower(name)) {
			v.add("EXE-01", at+".name", "header %q is in headers too; keep every line of one header in %s", name, linesArg)
		}
		if s, ok := m["value"].(string); ok && strings.ContainsAny(s, "\r\n") {
			v.add("EXE-01", at+".value", "header %s contains a line break; write the value on one line", name)
		}
	}
}

func (v *validation) checkChunked(args map[string]any) {
	if s, isText := args[chunkedArg].(string); isText && refs.Has(s) {
		v.add("EXE-01", "$.with."+chunkedArg, "%s must be true or false, not a reference", chunkedArg)
	}
	if on, _ := args[chunkedArg].(bool); on && len(presentForms(args)) == 0 {
		v.add(bodyRule, "$.with."+chunkedArg, "%s says how a body is sent, but the request has none; give one, or remove %s", chunkedArg, chunkedArg)
	}
}

func checkHeader(name string, raw any) (string, error) {
	if rule, why := forbiddenHeader(name); rule != "" {
		return "", fmt.Errorf("header %q can't be set by a specification: %s (%s)", name, why, rule)
	}
	if !validHeaderName(name) {
		return "", fmt.Errorf("header name %q is not a valid HTTP header name", name)
	}
	val, err := text(raw)
	if err != nil {
		return "", fmt.Errorf("header %s: %v", name, err)
	}
	if strings.ContainsAny(val, "\r\n") {
		return "", fmt.Errorf("header %s contains a line break after inserting saved values", name)
	}
	if control.InHeader(val) {
		return "", fmt.Errorf("header %s contains a control character", name)
	}
	return val, nil
}

func setHeaders(req *http.Request, a requestArgs) error {
	for _, name := range slices.Sorted(maps.Keys(a.Headers)) {
		val, err := checkHeader(name, a.Headers[name])
		if err != nil {
			return err
		}
		req.Header.Set(name, val)
	}
	replaced := map[string]bool{}
	for _, l := range a.HeaderLines {
		val, err := checkHeader(l.Name, l.Value)
		if err != nil {
			return err
		}
		if hasHeader(a.Headers, strings.ToLower(l.Name)) {
			return fmt.Errorf("header %q is in headers and in %s", l.Name, linesArg)
		}
		if key := http.CanonicalHeaderKey(l.Name); !replaced[key] {
			replaced[key] = true
			req.Header.Del(key)
		}
		req.Header.Add(l.Name, val)
	}
	return nil
}
