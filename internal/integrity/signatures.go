package integrity

import (
	"proctor/internal/expr"

	"github.com/bezmoradi/proctor/protocol/refs"
)

func (r *Report) checkSignatures(p, where string, with any) {
	seen := map[string]bool{}
	for _, name := range refs.NamesIn(with) {
		if !expr.IsHMAC(name) || seen[name] {
			continue
		}
		seen[name] = true
		h, err := expr.ParseHMAC(name)
		if err != nil {
			continue
		}
		for _, part := range h.Parts {
			if part.With == "" {
				continue
			}
			path, _ := expr.ParseRelative(part.With)
			raw, found := path.Select(with)
			text, isText := raw.(string)
			switch {
			case !found:
				r.add(Invalid, "EXE-02", p, "%s: with: ${%s}: with.%s isn't one of this step's arguments; name the argument whose text the signature covers, such as with.body_text", where, name, part.With)
			case !isText:
				r.add(Invalid, "EXE-02", p, "%s: with: ${%s}: with.%s is %s, not text; a signature covers exact text, so send the body as text, such as body_text, and sign that", where, name, part.With, expr.KindOf(raw))
			default:
				for _, inner := range refs.NamesIn(text) {
					if expr.IsHMAC(inner) {
						r.add(Invalid, "EXE-02", p, "%s: with: ${%s}: with.%s holds a signature itself, so neither could be computed first; sign an argument that holds no signature", where, name, part.With)
						break
					}
				}
			}
		}
	}
}
