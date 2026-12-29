package runner

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

const (
	lineBreak   = "\n"
	escapedDeep = 2
)

func unbroken(v string) string {
	return strings.ReplaceAll(strings.Trim(v, "\r\n"), "\r\n", lineBreak)
}

func forms(v string) []string {
	base := unbroken(v)
	if len(base) < minScrubbed {
		return nil
	}
	var out []string
	keep := func(form string) {
		if !slices.Contains(out, form) {
			out = append(out, form)
		}
	}
	for _, plain := range []string{v, base, strings.ReplaceAll(base, lineBreak, "\r\n"), strings.Join(strings.Fields(base), " ")} {
		keep(plain)
		keep(regexp.QuoteMeta(plain))
	}
	last := out
	for range escapedDeep {
		var next []string
		for _, form := range last {
			for _, html := range []bool{true, false} {
				next = append(next, inJSON(form, html))
			}
		}
		for _, form := range next {
			keep(form)
		}
		last = next
	}
	return out
}

func inJSON(text string, html bool) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(html)
	if err := enc.Encode(text); err != nil {
		panic("encoding a text as JSON: " + err.Error())
	}
	return b.String()[1 : b.Len()-len("\"\n")]
}
