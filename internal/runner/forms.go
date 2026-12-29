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
	if base == "" || len(v) < minScrubbed {
		return nil
	}
	if len(base) < minScrubbed {
		base = strings.ReplaceAll(v, "\r\n", lineBreak)
	}
	var out []string
	keep := func(form string) {
		if len(form) >= minScrubbed && !slices.Contains(out, form) {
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

func linePairs(v string) []string {
	var out []string
	before, gap := "", ""
	for line := range strings.SplitSeq(unbroken(v), lineBreak) {
		text := strings.TrimLeft(line, " \t")
		switch {
		case text == "":
			gap += line + lineBreak
			continue
		case before != "" && len(strings.TrimSpace(before))+len(strings.TrimSpace(text)) >= partShown:
			out = append(out, before+lineBreak+gap+line)
		}
		before, gap = text, ""
	}
	return out
}

func firstBreak(text string) int {
	at := strings.Index(text, lineBreak)
	if escaped := strings.Index(text, `\n`); escaped >= 0 && (at < 0 || escaped < at) {
		return escaped
	}
	return at
}
