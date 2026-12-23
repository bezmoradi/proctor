package protdiff

import (
	"bytes"
	"fmt"
	"hash/maphash"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
)

const (
	suppressionAdded        = "suppression_added"
	maxSuppressionsPerFile  = 20
	maxSuppressionLineRunes = 120
)

var suppressionDocExtensions = map[string]bool{".md": true, ".markdown": true, ".rst": true, ".adoc": true, ".txt": true}

type suppressionMarker struct {
	label   string
	word    []byte
	pattern *regexp.Regexp
}

type markerSpec struct {
	lead, opener, name, rest, tail string
	anyCase                        bool
}

var suppressionMarkers = buildSuppressionMarkers([]markerSpec{
	{lead: "//", opener: `//`, name: "nolint", rest: `\b`},
	{lead: "//", opener: `//`, name: "lint:ignore", rest: `\b`},
	{lead: "//", opener: `//`, name: "lint:file-ignore", rest: `\b`},
	{opener: `(?://|/\*|<!--)\s*`, name: "eslint-disable", rest: `(?:-line|-next-line)?\b`},
	{lead: "@", opener: `@`, name: "ts-ignore", rest: `\b`},
	{lead: "@", opener: `@`, name: "ts-expect-error", rest: `\b`},
	{lead: "@", opener: `@`, name: "ts-nocheck", rest: `\b`},
	{opener: `(?://|/\*)\s*`, name: "biome-ignore", rest: `\b`},
	{lead: "# ", opener: `#\s*`, name: "type:", rest: `\s*ignore\b`, tail: " ignore"},
	{lead: "# ", opener: `#\s*(?:(?:flake8|ruff):\s*)?`, name: "noqa", rest: `\b`, anyCase: true},
	{lead: "# ", opener: `#\s*`, name: "pylint:", rest: `\s*disable\b`, tail: " disable"},
	{lead: "# ", opener: `#\s*`, name: "pylint:", rest: `\s*skip-file\b`, tail: " skip-file"},
	{lead: "# ", opener: `#\s*`, name: "pyright:", rest: `\s*ignore\b`, tail: " ignore"},
	{lead: "# ", opener: `#\s*`, name: "mypy:", rest: `\s*ignore-errors\b`, tail: " ignore-errors"},
	{lead: "#[", opener: `#!?\[`, name: "allow("},
	{lead: "@", opener: `@`, name: "SuppressWarnings", rest: `\b`},
	{lead: "@", opener: `@(?:file:)?`, name: "Suppress("},
	{lead: "#", opener: `#\s*`, name: "pragma", rest: `\s+warning\s+disable\b`, tail: " warning disable"},
	{lead: "# ", opener: `#\s*`, name: "rubocop:", rest: `\s*disable\b`, tail: "disable"},
	{lead: "# ", opener: `#\s*`, name: "rubocop:", rest: `\s*todo\b`, tail: "todo"},
	{lead: "# ", opener: `#\s*`, name: "nosec", rest: `\b`},
	{opener: `(?://|#|/\*|--)\s*`, name: "NOSONAR", rest: `\b`},
	{lead: "# ", opener: `(?://|#|/\*)\s*`, name: "nosemgrep", rest: `\b`},
	{lead: "# ", opener: `#\s*`, name: "shellcheck", rest: `\s(?:.*\s)?disable=`, tail: " disable"},
	{lead: "@", opener: `@`, name: "phpstan-ignore", rest: `\b`},
	{lead: "@", opener: `@`, name: "psalm-suppress", rest: `\b`},
})

func buildSuppressionMarkers(specs []markerSpec) []suppressionMarker {
	out := make([]suppressionMarker, len(specs))
	for i, s := range specs {
		expr := `(?:^|\W)(?:` + s.opener + ")" + regexp.QuoteMeta(s.name) + s.rest
		if s.anyCase {
			expr = "(?i)" + expr
		}
		out[i] = suppressionMarker{label: s.lead + s.name + s.tail, word: []byte(strings.ToLower(s.name)), pattern: regexp.MustCompile(expr)}
	}
	return out
}

type addedSuppression struct {
	line   int
	marker string
	text   string
}

func suppressionsAdded(repo Source, configPath string, extra []string, b, h tamperSide) ([]Weakening, []Suppression, error) {
	root := path.Dir(configPath)
	scanned := func(p string, e gitrepo.Entry) bool {
		return e.Regular() && !integrity.Protected(p, root, extra) && !suppressionDocExtensions[strings.ToLower(path.Ext(p))]
	}
	movedAway := map[string]int{}
	for p, e := range b.tree {
		if _, kept := h.tree[p]; !kept && scanned(p, e) {
			movedAway[e.OID]++
		}
	}
	var out []Weakening
	var lines []Suppression
	for _, p := range slices.Sorted(maps.Keys(h.tree)) {
		e := h.tree[p]
		if !scanned(p, e) || !changedEntry(b.tree, h.tree, p) {
			continue
		}
		if movedAway[e.OID] > 0 {
			movedAway[e.OID]--
			continue
		}
		now, err := repo.Blob(e.OID)
		if err != nil {
			return nil, nil, err
		}
		was, err := blobOf(repo, b.tree, p)
		if err != nil {
			return nil, nil, err
		}
		found := findAddedSuppressions(was, now)
		for _, s := range found {
			if n := len(lines); n == 0 || lines[n-1] != (Suppression{Path: p, Line: s.line}) {
				lines = append(lines, Suppression{Path: p, Line: s.line})
			}
		}
		for i, s := range found {
			if i == maxSuppressionsPerFile {
				out = append(out, Weakening{File: p, Kind: suppressionAdded,
					Detail: moreSuppressions(len(found)-i, found[i-1].line)})
				break
			}
			out = append(out, Weakening{File: p, Kind: suppressionAdded,
				Detail: fmt.Sprintf("line %d adds %s: %q, which silences a lint, type or static-analysis check instead of fixing what it found", s.line, s.marker, s.text)})
		}
	}
	return out, lines, nil
}

func findAddedSuppressions(was, now []byte) []addedSuppression {
	seed := maphash.MakeSeed()
	old := map[uint64]int{}
	eachLine(was, func(_ int, l []byte) {
		old[maphash.Bytes(seed, l)]++
	})
	var out []addedSuppression
	var lower []byte
	eachLine(now, func(i int, l []byte) {
		if h := maphash.Bytes(seed, l); old[h] > 0 {
			old[h]--
			return
		}
		lower = asciiLower(lower[:0], l)
		for _, m := range suppressionMarkers {
			if bytes.Contains(lower, m.word) && m.pattern.Match(l) {
				out = append(out, addedSuppression{line: i + 1, marker: m.label, text: shortLine(string(l))})
			}
		}
	})
	return out
}

func eachLine(data []byte, do func(i int, line []byte)) {
	if len(data) == 0 {
		return
	}
	data = bytes.TrimSuffix(data, []byte("\n"))
	for i := 0; ; i++ {
		line, rest, more := bytes.Cut(data, []byte("\n"))
		do(i, bytes.TrimSuffix(line, []byte("\r")))
		if !more {
			return
		}
		data = rest
	}
}

func asciiLower(dst, src []byte) []byte {
	for _, c := range src {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst = append(dst, c)
	}
	return dst
}

func shortLine(l string) string {
	r := []rune(strings.TrimSpace(l))
	if len(r) <= maxSuppressionLineRunes {
		return string(r)
	}
	return string(r[:maxSuppressionLineRunes]) + "…"
}

func moreSuppressions(n, after int) string {
	if n == 1 {
		return fmt.Sprintf("1 more added suppression after line %d isn't listed; read the file diff for it", after)
	}
	return fmt.Sprintf("%d more added suppressions after line %d aren't listed one by one; read the file diff for each", n, after)
}
