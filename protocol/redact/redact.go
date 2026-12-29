package redact

import (
	"strings"

	"github.com/bezmoradi/proctor/protocol/secretname"
)

const Mark = "[redacted]"

var Headers = []string{"authorization", "cookie", "private-token", "proxy-authorization", "set-cookie", "x-api-key", "x-auth-token", "x-subject-token"}

func Fields(v any, paths [][]string) (kept any, changed bool) {
	if len(paths) == 0 {
		return v, false
	}
	kept = clone(v)
	for _, p := range paths {
		if hide(kept, p) {
			changed = true
		}
	}
	return kept, changed
}

func clone(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = clone(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = clone(e)
		}
		return out
	}
	return v
}

func hide(v any, path []string) (changed bool) {
	switch x := v.(type) {
	case map[string]any:
		field, ok := x[path[0]]
		switch {
		case !ok:
		case len(path) == 1:
			x[path[0]] = Mark
			changed = true
		default:
			changed = hide(field, path[1:])
		}
	case []any:
		for _, e := range x {
			if hide(e, path) {
				changed = true
			}
		}
	}
	return changed
}

func CredentialHeader(name string) bool {
	switch strings.ToLower(name) {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	}
	return false
}

func Values(text string, values ...string) string {
	for _, v := range values {
		if v != "" {
			text = strings.ReplaceAll(text, v, Mark)
		}
	}
	return text
}

func SensitiveFields(v any) any { return hideTexts(v, false) }

func hideTexts(v any, sensitive bool) any {
	switch x := v.(type) {
	case string:
		if sensitive {
			return Mark
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = hideTexts(e, sensitive || secretname.Sensitive(k))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = hideTexts(e, sensitive)
		}
		return out
	}
	return v
}
