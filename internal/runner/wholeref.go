package runner

import (
	"encoding/json"

	"proctor/internal/expr"

	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

func textWhereText(argsSchema, written, resolved any) any {
	sh, errs := schema.ShapeOf(argsSchema)
	if argsSchema == nil || len(errs) > 0 {
		return resolved
	}
	return asText(sh, written, resolved)
}

func asText(sh schema.Shape, written, resolved any) any {
	switch w := written.(type) {
	case string:
		if _, whole := refs.Whole(w); !whole {
			return resolved
		}
		var kind string
		switch resolved.(type) {
		case json.Number:
			kind = "number"
		case bool:
			kind = "boolean"
		default:
			return resolved
		}
		if !sh.Allows(kind) && sh.Allows("string") {
			return expr.ToText(resolved)
		}
	case map[string]any:
		r, ok := resolved.(map[string]any)
		if !ok {
			return resolved
		}
		for k, wv := range w {
			if refs.Has(k) {
				continue
			}
			if rv, has := r[k]; has {
				if field, ok := sh.Field(k); ok {
					r[k] = asText(field, wv, rv)
				}
			}
		}
	case []any:
		r, ok := resolved.([]any)
		if !ok || len(r) != len(w) {
			return resolved
		}
		item := sh.Item()
		for i := range w {
			r[i] = asText(item, w[i], r[i])
		}
	}
	return resolved
}
